package generator

import (
	"sync"

	"golang.org/x/tools/go/packages"
)

// Cache memoizes loaded packages by import path. It is safe to share between
// goroutines.
type Cache struct {
	mu         sync.Mutex
	packageMap map[string]interface{}
}

type FakeCache struct{}

func (c *FakeCache) Load(packagePath string) ([]*packages.Package, bool)    { return nil, false }
func (c *FakeCache) Store(packagePath string, packages []*packages.Package) {}

type Cacher interface {
	Load(packagePath string) ([]*packages.Package, bool)
	Store(packagePath string, packages []*packages.Package)
}

// Preloader is a Cacher that can load the packages of many directories at
// once.
type Preloader interface {
	Cacher
	Preload(workingDir string, dirs []string) error
}

// Preload loads the packages in dirs with a single call to go list and stores
// each directory's packages under the directory's path, which is where a
// directive for "." looks for them. Loading them together is far cheaper than
// loading them as each one is needed. A directory that could not be loaded is
// not stored, so NewFake loads it, and reports why it could not be loaded,
// when a fake needs it.
func (c *Cache) Preload(workingDir string, dirs []string) error {
	if len(dirs) == 0 {
		return nil
	}
	p, err := loadPackageRoots(workingDir, dirs...)
	if err != nil {
		return err
	}

	byDir := map[string][]*packages.Package{}
	for _, pkg := range p {
		if dir := packageDir(pkg); dir != "" {
			byDir[canonicalDir(dir)] = append(byDir[canonicalDir(dir)], pkg)
		}
	}
	for _, dir := range dirs {
		if group := byDir[canonicalDir(dir)]; len(group) > 0 {
			c.Store(dir, group)
		}
	}
	return nil
}

func (c *Cache) Load(packagePath string) ([]*packages.Package, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.packageMap[packagePath]
	if !ok {
		return nil, false
	}
	packages, ok := p.([]*packages.Package)
	return packages, ok
}

func (c *Cache) Store(packagePath string, packages []*packages.Package) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.packageMap == nil {
		c.packageMap = map[string]interface{}{}
	}
	c.packageMap[packagePath] = packages
}
