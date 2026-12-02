package command

import (
	"errors"
	"fmt"
	"go/build"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/tools/go/packages"
)

func Detect(cwd string, args []string, generateMode bool) ([]Invocation, error) {
	if generateMode {
		invocations, _, err := scanDir(cwd)
		return invocations, err
	}

	file := os.Getenv("GOFILE")
	var lineno int
	if goline, err := strconv.Atoi(os.Getenv("GOLINE")); err == nil {
		lineno = goline
	}

	i, err := NewInvocation(file, lineno, args)
	if err != nil {
		return nil, err
	}
	i.Dir = cwd
	return []Invocation{i}, nil
}

// DetectPackages is Detect in generate mode for every package that matches
// patterns, which are interpreted as "go list" would, relative to cwd. Packages
// without //counterfeiter:generate directives contribute nothing. A matching
// package whose //go:generate line invokes "counterfeiter -generate" with
// flags passes those flags on as GenerateArgs, since there is no such line to
// read the defaults from when counterfeiter runs once for many packages.
func DetectPackages(cwd string, patterns []string) ([]Invocation, error) {
	dirs, err := packageDirs(cwd, patterns)
	if err != nil {
		return nil, err
	}

	var result []Invocation
	for _, dir := range dirs {
		invocations, generateArgs, err := scanDir(dir)
		var noGoFiles *build.NoGoError
		if errors.As(err, &noGoFiles) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for i := range invocations {
			invocations[i].GenerateArgs = generateArgs
		}
		result = append(result, invocations...)
	}
	return result, nil
}

// packageDirs lists the directories of the packages matching patterns,
// without loading any package beyond its name and file list.
func packageDirs(cwd string, patterns []string) ([]string, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return nil, err
	}
	pkgs, err := packages.Load(&packages.Config{Mode: packages.NeedName | packages.NeedFiles, Dir: abs}, patterns...)
	if err != nil {
		return nil, err
	}

	var dirs []string
	seen := map[string]bool{}
	for _, pkg := range pkgs {
		if pkg.Dir == "" {
			if len(pkg.Errors) > 0 {
				return nil, fmt.Errorf("%s: %v", strings.Join(patterns, " "), pkg.Errors[0])
			}
			continue
		}
		if !seen[pkg.Dir] {
			seen[pkg.Dir] = true
			dirs = append(dirs, pkg.Dir)
		}
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf("no packages match %s", strings.Join(patterns, " "))
	}
	return dirs, nil
}

type Invocation struct {
	Args []string
	Line int
	File string

	// Dir is the directory of the package the invocation was found in, and
	// the directory it runs in.
	Dir string

	// GenerateArgs holds the arguments of the "counterfeiter -generate"
	// invocation in the package's //go:generate line. It is only set by
	// DetectPackages.
	GenerateArgs []string
}

func NewInvocation(file string, line int, args []string) (Invocation, error) {
	if len(args) < 1 {
		return Invocation{}, fmt.Errorf("%s:%v an invocation of counterfeiter must have arguments", file, line)
	}
	i := Invocation{
		File: file,
		Line: line,
		Args: args,
	}
	return i, nil
}

// scanDir finds the //counterfeiter:generate directives in the package in
// dir, and the arguments of the first "counterfeiter -generate" invocation in
// its //go:generate lines.
func scanDir(dir string) ([]Invocation, []string, error) {
	var result []Invocation
	var generateArgs []string
	// Find all the go files
	pkg, err := build.ImportDir(dir, build.IgnoreVendor)
	if err != nil {
		return nil, nil, err
	}

	gofiles := make([]string, 0, len(pkg.GoFiles)+len(pkg.CgoFiles)+len(pkg.TestGoFiles)+len(pkg.XTestGoFiles))
	gofiles = append(gofiles, pkg.GoFiles...)
	gofiles = append(gofiles, pkg.CgoFiles...)
	gofiles = append(gofiles, pkg.TestGoFiles...)
	gofiles = append(gofiles, pkg.XTestGoFiles...)
	sort.Strings(gofiles)

	for _, file := range gofiles {
		invocations, args, err := scanFile(dir, file)
		if err != nil {
			return nil, nil, err
		}
		result = append(result, invocations...)
		if generateArgs == nil {
			generateArgs = args
		}
	}

	return result, generateArgs, nil
}

func scanFile(dir string, file string) ([]Invocation, []string, error) {
	str, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return nil, nil, err
	}
	lines := strings.Split(string(str), "\n")

	var result []Invocation
	var generateArgs []string
	line := 0
	for i := range lines {
		line++
		if generateArgs == nil {
			generateArgs, _ = generateLineArgs(lines[i])
		}
		args, ok := matchForString(lines[i])
		if !ok {
			continue
		}
		inv, err := NewInvocation(file, line, args)
		if err != nil {
			return nil, nil, err
		}
		inv.Dir = dir

		result = append(result, inv)
	}

	return result, generateArgs, nil
}

const goGenerateDirectivePrefix = "//go:generate "

var counterfeiterTool = regexp.MustCompile(`(^|[/\\])counterfeiter(/v[0-9]+)?(\.exe)?$`)

// generateLineArgs returns the arguments that follow counterfeiter in a
// "//go:generate" line that runs it with -generate. The line is split into
// words the way "go generate" does, so a quoted word is a single argument.
func generateLineArgs(line string) ([]string, bool) {
	if !strings.HasPrefix(line, goGenerateDirectivePrefix) {
		return nil, false
	}
	words := splitWords(line[len(goGenerateDirectivePrefix):])
	for i, word := range words {
		if strings.HasPrefix(word, "-") || !counterfeiterTool.MatchString(word) {
			continue
		}
		args := words[i+1:]
		if !slices.ContainsFunc(args, isGenerateFlag) {
			return nil, false
		}
		return args, true
	}
	return nil, false
}

func isGenerateFlag(arg string) bool {
	switch arg {
	case "-generate", "--generate", "-generate=true", "--generate=true":
		return true
	}
	return false
}

// splitWords splits s at white space, treating a double-quoted word as a
// single word with its quotes removed.
func splitWords(s string) []string {
	var words []string
	for {
		s = strings.TrimLeftFunc(s, unicode.IsSpace)
		if s == "" {
			return words
		}
		if s[0] == '"' {
			if end := closingQuote(s); end > 0 {
				if word, err := strconv.Unquote(s[:end+1]); err == nil {
					words = append(words, word)
					s = s[end+1:]
					continue
				}
			}
		}
		end := strings.IndexFunc(s, unicode.IsSpace)
		if end < 0 {
			end = len(s)
		}
		words = append(words, s[:end])
		s = s[end:]
	}
}

// closingQuote returns the index of the quote that ends the quoted string
// starting at s[0], or -1.
func closingQuote(s string) int {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return -1
}

const generateDirectivePrefix = "//counterfeiter:generate "

func matchForString(s string) ([]string, bool) {
	if !strings.HasPrefix(s, generateDirectivePrefix) {
		return nil, false
	}
	return stringToArgs(s[len(generateDirectivePrefix):]), true
}

func stringToArgs(s string) []string {
	a := strings.Fields(s)
	result := []string{
		"counterfeiter",
	}
	result = append(result, a...)
	return result
}
