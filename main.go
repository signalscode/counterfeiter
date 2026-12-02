package main

import (
	"errors"
	"fmt"
	"go/format"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/pprof"

	"github.com/maxbrunsfeld/counterfeiter/v6/arguments"
	"github.com/maxbrunsfeld/counterfeiter/v6/command"
	"github.com/maxbrunsfeld/counterfeiter/v6/generator"
	"golang.org/x/sync/errgroup"
)

func main() {
	debug.SetGCPercent(-1)

	if err := run(); err != nil {
		fail("%v", err)
	}
}

func run() error {
	profile := os.Getenv("COUNTERFEITER_PROFILE") != ""
	if profile {
		p, err := filepath.Abs(filepath.Join(".", "counterfeiter.profile"))
		if err != nil {
			return err
		}
		f, err := os.Create(p)
		if err != nil {
			return err
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			return err
		}
		fmt.Printf("Profile: %s\n", p)
		defer pprof.StopCPUProfile()
	}

	log.SetFlags(log.Lshortfile)
	if !isDebug() {
		log.SetOutput(io.Discard)
	}

	cwd, err := os.Getwd()
	if err != nil {
		return errors.New("Error - couldn't determine current working directory")
	}

	var cache generator.Cacher
	var headerReader generator.FileReader
	if disableCache() {
		cache = &generator.FakeCache{}
		headerReader = &generator.SimpleFileReader{}
	} else {
		cache = &generator.Cache{}
		headerReader = &generator.CachedFileReader{}
	}
	var invocations []command.Invocation
	var args *arguments.ParsedArguments
	args, _ = arguments.New(os.Args, cwd, filepath.EvalSymlinks, os.Stat)
	generateMode := false
	if args != nil {
		generateMode = args.GenerateMode
	}
	if !generateMode && shouldPrintGenerateWarning() {
		fmt.Printf("\nWARNING: Invoking counterfeiter multiple times from \"go generate\" is slow.\nConsider using counterfeiter:generate directives to speed things up.\nSee https://github.com/maxbrunsfeld/counterfeiter#step-2b---add-counterfeitergenerate-directives for more information.\nSet the \"COUNTERFEITER_NO_GENERATE_WARNING\" environment variable to suppress this message.\n\n")
	}
	// "-generate ./..." generates the directives of many packages in this one
	// process, so the packages they fake are loaded together, not once each.
	patternMode := generateMode && len(args.Patterns) > 0
	if patternMode {
		invocations, err = command.DetectPackages(cwd, args.Patterns)
	} else {
		invocations, err = command.Detect(cwd, os.Args, generateMode)
	}
	if err != nil {
		return err
	}
	if patternMode {
		if err := preload(cache, cwd, invocations); err != nil {
			return err
		}
	}

	if patternMode {
		return generateAll(cwd, args, invocations, cache, headerReader)
	}

	for i := range invocations {
		// Flags on the '//go:generate ... -generate' line are the defaults for
		// every '//counterfeiter:generate' directive in the package.
		a, err := arguments.New(invocations[i].Args, invocations[i].Dir, filepath.EvalSymlinks, os.Stat, arguments.WithDefaults(args))
		if err != nil {
			return err
		}

		err = generate(cwd, invocations[i].Dir, a, cache, headerReader)
		if err != nil {
			return err
		}
	}
	return nil
}

// generateAll generates the fakes of invocations, which came from many
// packages, concurrently. Each fake is reported as one line when it is done.
func generateAll(cwd string, commandLine *arguments.ParsedArguments, invocations []command.Invocation, cache generator.Cacher, headerReader generator.FileReader) error {
	parsed := make([]*arguments.ParsedArguments, len(invocations))
	for i, inv := range invocations {
		// There is no go:generate line to read a package's defaults from, so
		// they come from the line in the package instead.
		defaults, err := packageDefaults(commandLine, inv)
		if err != nil {
			return invocationError(cwd, inv, err)
		}
		parsed[i], err = arguments.New(inv.Args, inv.Dir, filepath.EvalSymlinks, os.Stat, arguments.WithDefaults(defaults))
		if err != nil {
			return invocationError(cwd, inv, err)
		}
	}

	var group errgroup.Group
	group.SetLimit(runtime.GOMAXPROCS(0))
	for i := range invocations {
		group.Go(func() error {
			a := parsed[i]
			f, err := newFake(invocations[i].Dir, a, cache, headerReader)
			if err != nil {
				return invocationError(cwd, invocations[i], err)
			}
			if err := generateFake(f, a); err != nil {
				return invocationError(cwd, invocations[i], err)
			}
			if !a.Quiet {
				msg, err := startingMessage(cwd, a.OutputPath, f.Name)
				if err != nil {
					return invocationError(cwd, invocations[i], err)
				}
				fmt.Fprint(os.Stderr, msg+"Done\n")
			}
			return nil
		})
	}
	return group.Wait()
}

// invocationError says which directive err is about, since the fakes of many
// packages are generated at once.
func invocationError(cwd string, inv command.Invocation, err error) error {
	file := filepath.Join(inv.Dir, inv.File)
	if rel, relErr := filepath.Rel(cwd, file); relErr == nil {
		file = rel
	}
	return fmt.Errorf("%s:%d: %w", file, inv.Line, err)
}

// preload loads the packages that directives for "." in the invocations'
// directories fake, all at once.
func preload(cache generator.Cacher, cwd string, invocations []command.Invocation) error {
	p, ok := cache.(generator.Preloader)
	if !ok {
		return nil
	}
	var dirs []string
	seen := map[string]bool{}
	for _, inv := range invocations {
		if !seen[inv.Dir] {
			seen[inv.Dir] = true
			dirs = append(dirs, inv.Dir)
		}
	}
	return p.Preload(cwd, dirs)
}

// packageDefaults returns the defaults for the directives of inv's package:
// the flags on the package's '//go:generate ... -generate' line, then the
// flags given on the command line.
func packageDefaults(commandLine *arguments.ParsedArguments, inv command.Invocation) (*arguments.ParsedArguments, error) {
	if len(inv.GenerateArgs) == 0 {
		return commandLine, nil
	}
	return arguments.New(append([]string{"counterfeiter"}, inv.GenerateArgs...), inv.Dir, filepath.EvalSymlinks, os.Stat, arguments.WithDefaults(commandLine))
}

func isDebug() bool {
	return os.Getenv("COUNTERFEITER_DEBUG") != ""
}

func disableCache() bool {
	return os.Getenv("COUNTERFEITER_DISABLECACHE") != ""
}

func shouldPrintGenerateWarning() bool {
	return invokedByGoGenerate() && os.Getenv("COUNTERFEITER_NO_GENERATE_WARNING") == ""
}

func invokedByGoGenerate() bool {
	return os.Getenv("DOLLAR") == "$"
}

// generate writes the fake args describes. It runs in workingDir and reports
// the fake's path relative to reportDir.
func generate(reportDir, workingDir string, args *arguments.ParsedArguments, cache generator.Cacher, headerReader generator.FileReader) error {
	f, err := newFake(workingDir, args, cache, headerReader)
	if err != nil {
		return err
	}

	if !args.Quiet {
		msg, err := startingMessage(reportDir, args.OutputPath, f.Name)
		if err != nil {
			return err
		}
		fmt.Fprint(os.Stderr, msg)
	}

	if err := generateFake(f, args); err != nil {
		return err
	}

	if !args.Quiet {
		fmt.Fprint(os.Stderr, "Done\n")
	}

	return nil
}

// generateFake generates f's code and writes it where args says.
func generateFake(f *generator.Fake, args *arguments.ParsedArguments) error {
	b, err := f.Generate(true)
	if err != nil {
		return err
	}

	return printCode(b, args.OutputPath, args.PrintToStdOut)
}

func newFake(workingDir string, args *arguments.ParsedArguments, cache generator.Cacher, headerReader generator.FileReader) (*generator.Fake, error) {
	mode := generator.InterfaceOrFunction
	if args.GenerateInterfaceAndShimFromPackageDirectory {
		mode = generator.Package
	}

	headerContent, err := headerReader.Get(workingDir, args.HeaderFile)
	if err != nil {
		return nil, err
	}

	opts := []generator.Option{generator.WithDestinationDir(filepath.Dir(args.OutputPath))}
	if args.TestPackage {
		opts = append(opts, generator.WithTestPackage())
	}
	if args.FakeNameExplicit {
		opts = append(opts, generator.WithExplicitName())
	}
	return generator.NewFake(mode, args.InterfaceName, args.PackagePath, args.FakeImplName, args.DestinationPackageName, headerContent, workingDir, cache, opts...)
}

func printCode(code []byte, outputPath string, printToStdOut bool) error {
	formattedCode, err := format.Source(code)
	if err != nil {
		return err
	}

	if printToStdOut {
		fmt.Println(string(formattedCode))
		return nil
	}
	_ = os.MkdirAll(filepath.Dir(outputPath), 0777)
	file, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("Couldn't create fake file - %v", err)
	}

	_, err = file.Write(formattedCode)
	if err != nil {
		return fmt.Errorf("Couldn't write to fake file - %v", err)
	}
	return nil
}

func startingMessage(workingDir string, outputPath, fakeName string) (string, error) {
	rel, err := filepath.Rel(workingDir, outputPath)
	if err != nil {
		return "", err
	}

	msg := fmt.Sprintf("Writing `%s` to `%s`... ", fakeName, rel)
	if isDebug() {
		msg = msg + "\n"
	}
	return msg, nil
}

func fail(s string, args ...interface{}) {
	fmt.Printf("\n"+s+"\n", args...)
	os.Exit(1)
}
