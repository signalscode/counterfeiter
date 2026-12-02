package command_test

import (
	"log"
	"os"
	"path/filepath"
	"testing"

	"github.com/maxbrunsfeld/counterfeiter/v6/command"
	. "github.com/onsi/gomega"
	"github.com/sclevine/spec"
	"github.com/sclevine/spec/report"
)

func TestRunner(t *testing.T) {
	spec.Run(t, "Runner", testRunner, spec.Report(report.Terminal{}))
}

func testRunner(t *testing.T, when spec.G, it spec.S) {
	reset := func() {
		os.Unsetenv("DOLLAR")
		os.Unsetenv("GOFILE")
		os.Unsetenv("GOLINE")
		os.Unsetenv("GOPACKAGE")
	}

	it.Before(func() {
		RegisterTestingT(t)
		reset()
		log.SetFlags(log.Llongfile)
	})

	it.After(func() {
		reset()
	})

	when("counterfeiter has been invoked directly", func() {
		it.Before(func() {
		})

		it("creates an invocation", func() {
			i, err := command.Detect(filepath.Join(".", "..", "fixtures"), []string{"counterfeiter", ".", "AliasedInterface"}, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(i).NotTo(BeNil())
			Expect(i).To(HaveLen(1))
			Expect(i[0].Args).To(HaveLen(3))
			Expect(i[0].Args[1]).To(Equal("."))
			Expect(i[0].Args[2]).To(Equal("AliasedInterface"))
		})
	})

	when("counterfeiter is invoked in generate mode", func() {
		it.Before(func() {
			os.Unsetenv("DOLLAR")
			os.Unsetenv("GOFILE")
			os.Unsetenv("GOLINE")
			os.Unsetenv("GOPACKAGE")
		})

		it("creates invocations", func() {
			i, err := command.Detect(filepath.Join(".", "..", "fixtures"), []string{"counterfeiter", ".", "AliasedInterface"}, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(i).NotTo(BeNil())
			Expect(len(i)).To(Equal(21))
			Expect(i[0].File).To(Equal("aliased_interfaces.go"))
			Expect(i[0].Line).To(Equal(6))
			Expect(i[0].Args).To(HaveLen(3))
			Expect(i[0].Args[0]).To(Equal("counterfeiter"))
			Expect(i[0].Args[1]).To(Equal("."))
			Expect(i[0].Args[2]).To(Equal("AliasedInterface"))
		})
	})

	when("counterfeiter is invoked in generate mode with package patterns", func() {
		var fixtures string

		it.Before(func() {
			var err error
			fixtures, err = filepath.Abs(filepath.Join("..", "fixtures"))
			Expect(err).NotTo(HaveOccurred())
		})

		it("finds the directives of every matching package, each with its directory", func() {
			i, err := command.DetectPackages(fixtures, []string{"./genericinterface", "./externalpkg"})
			Expect(err).NotTo(HaveOccurred())
			Expect(i).To(HaveLen(7))
			Expect(i[0].Dir).To(Equal(filepath.Join(fixtures, "genericinterface")))
			Expect(i[0].File).To(Equal("genericinterface.go"))
			Expect(i[0].Args[0]).To(Equal("counterfeiter"))
			Expect(i[6].Dir).To(Equal(filepath.Join(fixtures, "externalpkg")))
			Expect(i[6].File).To(Equal("aliased_interface.go"))
		})

		it("expands ... patterns into the subpackages", func() {
			i, err := command.DetectPackages(fixtures, []string{"./..."})
			Expect(err).NotTo(HaveOccurred())
			Expect(len(i)).To(BeNumerically(">", 21))
			dirs := map[string]bool{}
			for _, inv := range i {
				Expect(filepath.IsAbs(inv.Dir)).To(BeTrue(), inv.Dir)
				dirs[inv.Dir] = true
			}
			Expect(dirs).To(HaveKey(fixtures))
			Expect(dirs).To(HaveKey(filepath.Join(fixtures, "headers", "defaultheader")))
		})

		it("skips packages without counterfeiter:generate directives", func() {
			i, err := command.DetectPackages(fixtures, []string{"./samepackage", "./seeded"})
			Expect(err).NotTo(HaveOccurred())
			Expect(i).To(BeEmpty())
		})

		it("reports the arguments of the -generate line that governs a package", func() {
			i, err := command.DetectPackages(fixtures, []string{"./genericinterface", "./headers/defaultheader", "./generate_defaults"})
			Expect(err).NotTo(HaveOccurred())
			byDir := map[string][]string{}
			for _, inv := range i {
				byDir[filepath.Base(inv.Dir)] = inv.GenerateArgs
			}
			Expect(byDir["genericinterface"]).To(Equal([]string{"-generate"}))
			Expect(byDir["defaultheader"]).To(Equal([]string{"-header", "../default.header.go.txt", "-generate"}))
			Expect(byDir["generate_defaults"]).To(Equal([]string{"-generate", "-o", "fakes", "-fake-name-template", "The{{.TargetName}}Imposter"}))
		})

		it("returns an error when a pattern matches nothing", func() {
			_, err := command.DetectPackages(fixtures, []string{"./nonexistent/..."})
			Expect(err).To(HaveOccurred())
		})
	})

	when("counterfeiter is invoked in generate mode in the current directory", func() {
		it("records the directory every directive was found in", func() {
			cwd := filepath.Join(".", "..", "fixtures")
			i, err := command.Detect(cwd, []string{"counterfeiter", "-generate"}, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(i).NotTo(BeEmpty())
			for _, inv := range i {
				Expect(inv.Dir).To(Equal(cwd))
			}
		})
	})

	when("counterfeiter has been invoked by go generate", func() {
		it.Before(func() {
			os.Setenv("DOLLAR", "$")
			os.Setenv("GOFILE", "aliased_interfaces.go")
			os.Setenv("GOLINE", "5")
			os.Setenv("GOPACKAGE", "fixtures")
		})

		it("creates invocations but does not include generate mode as an invocation", func() {
			i, err := command.Detect(filepath.Join(".", "..", "fixtures"), []string{"counterfeiter", ".", "AliasedInterface"}, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(i).NotTo(BeNil())
			Expect(len(i)).To(Equal(1))
			Expect(i[0].File).To(Equal("aliased_interfaces.go"))
			Expect(i[0].Line).To(Equal(5))
			Expect(i[0].Args).To(HaveLen(3))
			Expect(i[0].Args[0]).To(Equal("counterfeiter"))
			Expect(i[0].Args[1]).To(Equal("."))
			Expect(i[0].Args[2]).To(Equal("AliasedInterface"))
		})
	})
}
