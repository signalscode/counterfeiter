package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega"

	"github.com/maxbrunsfeld/counterfeiter/v6/arguments"
	"github.com/maxbrunsfeld/counterfeiter/v6/command"
	"github.com/maxbrunsfeld/counterfeiter/v6/generator"
)

func parse(g *WithT, dir string, args ...string) *arguments.ParsedArguments {
	parsed, err := arguments.New(append([]string{"counterfeiter"}, args...), dir, filepath.EvalSymlinks, os.Stat)
	g.Expect(err).NotTo(HaveOccurred())
	return parsed
}

func TestPackageDefaults(t *testing.T) {
	g := NewWithT(t)
	dir := t.TempDir()
	commandLine := parse(g, dir, "-generate", "-q", "-o", "fake")

	t.Run("without a go:generate line they are the command line's", func(t *testing.T) {
		g := NewWithT(t)
		defaults, err := packageDefaults(commandLine, command.Invocation{Dir: dir})
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(defaults).To(BeIdenticalTo(commandLine))
	})

	t.Run("the go:generate line's flags come first, then the command line's", func(t *testing.T) {
		g := NewWithT(t)
		defaults, err := packageDefaults(commandLine, command.Invocation{
			Dir:          dir,
			GenerateArgs: []string{"-header", "generic.txt", "-o", "other", "-generate"},
		})
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(defaults.HeaderFile).To(Equal("generic.txt"))
		g.Expect(defaults.OutputPath).To(Equal("other"))
		g.Expect(defaults.Quiet).To(BeTrue())
	})

	t.Run("a go:generate line that does not parse is an error", func(t *testing.T) {
		g := NewWithT(t)
		_, err := packageDefaults(commandLine, command.Invocation{Dir: dir, GenerateArgs: []string{"-generate", "-fake-name-template", "{{.TargetName"}})
		g.Expect(err).To(HaveOccurred())
	})
}

func TestGenerateAll(t *testing.T) {
	log.SetOutput(io.Discard)
	g := NewWithT(t)
	fixtures, err := filepath.Abs("fixtures")
	g.Expect(err).NotTo(HaveOccurred())

	t.Run("writes the fakes of every directive in the matching packages", func(t *testing.T) {
		g := NewWithT(t)
		out := filepath.Join(t.TempDir(), "fakes")
		commandLine := parse(g, fixtures, "-generate", "-q", "-o", out)
		invocations, err := command.DetectPackages(fixtures, []string{"./genericinterface", "./externalpkg"})
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(invocations).To(HaveLen(7))

		cache := &generator.Cache{}
		g.Expect(preload(cache, fixtures, invocations)).To(Succeed())
		g.Expect(generateAll(fixtures, commandLine, invocations, cache, &generator.CachedFileReader{})).To(Succeed())

		files, err := os.ReadDir(out)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(files).To(HaveLen(7))
		b, err := os.ReadFile(filepath.Join(out, "fake_generic_interface_any.go"))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(string(b)).To(ContainSubstring("type FakeGenericInterfaceAny[T"))
	})

	t.Run("names the directive that failed", func(t *testing.T) {
		g := NewWithT(t)
		module := t.TempDir()
		g.Expect(os.WriteFile(filepath.Join(module, "go.mod"), []byte("module example.com/broken\n\ngo 1.18\n"), 0o644)).To(Succeed())
		g.Expect(os.Mkdir(filepath.Join(module, "pkg"), 0o755)).To(Succeed())
		src := "package pkg\n\n//counterfeiter:generate . Missing\n\ntype Present interface{}\n"
		g.Expect(os.WriteFile(filepath.Join(module, "pkg", "pkg.go"), []byte(src), 0o644)).To(Succeed())

		invocations, err := command.DetectPackages(module, []string{"./..."})
		g.Expect(err).NotTo(HaveOccurred())

		err = generateAll(module, parse(g, module, "-generate", "-q"), invocations, &generator.Cache{}, &generator.CachedFileReader{})
		g.Expect(err).To(MatchError(ContainSubstring(filepath.Join("pkg", "pkg.go") + ":3:")))
		g.Expect(err).To(MatchError(ContainSubstring("Missing")))
	})
}
