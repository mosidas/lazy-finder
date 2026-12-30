// Command lazy-finder is a lazygit-style terminal file manager modelled on the
// macOS Finder column view.
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/mosidas/lazy-finder/internal/selfupdate"
	"github.com/mosidas/lazy-finder/internal/ui"
)

// version is set by make dist. It is empty in a development build.
var version string

func main() {
	themeFlag := flag.String("theme", "", fmt.Sprintf("colour theme: %s (default %s; env LAZY_FINDER_THEME)",
		strings.Join(ui.ThemeNames(), ", "), ui.DefaultThemeName))
	versionFlag := flag.Bool("version", false, "print the version and exit")
	updateFlag := flag.Bool("update", false, "replace this executable with the latest release and exit")
	flag.Parse()

	if *versionFlag {
		if version == "" {
			fmt.Println("development build")
		} else {
			fmt.Println(version)
		}
		return
	}
	if *updateFlag {
		if err := update(); err != nil {
			fmt.Fprintln(os.Stderr, "lazy-finder:", err)
			os.Exit(1)
		}
		return
	}

	start := "."
	if flag.NArg() > 0 {
		start = flag.Arg(0)
	}

	theme, err := ui.LookupTheme(ui.ResolveThemeName(*themeFlag, os.Getenv("LAZY_FINDER_THEME")))
	if err != nil {
		fmt.Fprintln(os.Stderr, "lazy-finder:", err)
		os.Exit(1)
	}

	model, err := ui.New(start, theme)
	if err != nil {
		fmt.Fprintln(os.Stderr, "lazy-finder:", err)
		os.Exit(1)
	}

	p := tea.NewProgram(model, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "lazy-finder:", err)
		os.Exit(1)
	}
}

func update() error {
	u, err := selfupdate.New(version, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	latest, err := u.Run()
	if err != nil {
		return err
	}
	if latest == version {
		fmt.Println(version, "is the latest version")
		return nil
	}
	fmt.Println("updated", version, "to", latest)
	return nil
}
