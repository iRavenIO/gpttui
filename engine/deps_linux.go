package engine

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Chrome for Testing needs the usual desktop libraries (its deb.deps and
// rpm.deps). A desktop has them; a minimal system may not. ensureLibs finds
// the missing ones with ldd and offers to install them with the system's
// package manager.

type pkgManager struct {
	bin     string   // what to look for in PATH
	install []string // install command, without sudo
	pkgs    []string // Chrome's libraries in this distribution's names
}

var pkgManagers = []pkgManager{
	{"apt-get", []string{"apt-get", "install", "-y"}, []string{
		"ca-certificates", "fonts-liberation", "libasound2", "libatk-bridge2.0-0", "libatk1.0-0", "libcups2",
		"libgbm1", "libgtk-3-0", "libnspr4", "libnss3", "libpango-1.0-0", "libxcomposite1", "libxdamage1",
		"libxkbcommon0", "libxrandr2"}},
	{"dnf", []string{"dnf", "install", "-y"}, []string{
		"ca-certificates", "liberation-fonts", "alsa-lib", "at-spi2-atk", "cups-libs", "mesa-libgbm", "gtk3",
		"nspr", "nss", "pango", "libXcomposite", "libXdamage", "libxkbcommon", "libXrandr"}},
	{"zypper", []string{"zypper", "--non-interactive", "install"}, []string{
		"ca-certificates", "liberation-fonts", "libasound2", "libatk-bridge-2_0-0", "libcups2", "libgbm1",
		"libgtk-3-0", "mozilla-nspr", "mozilla-nss", "libpango-1_0-0", "libXcomposite1", "libXdamage1",
		"libxkbcommon0", "libXrandr2"}},
	{"pacman", []string{"pacman", "-S", "--needed", "--noconfirm"}, []string{
		"ca-certificates", "ttf-liberation", "alsa-lib", "at-spi2-core", "libcups", "mesa", "gtk3", "nspr", "nss",
		"pango", "libxcomposite", "libxdamage", "libxkbcommon", "libxrandr"}},
}

// parseMissing reads ldd output and returns the libraries it could not find.
func parseMissing(lddOutput string) []string {
	var miss []string
	sc := bufio.NewScanner(strings.NewReader(lddOutput))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasSuffix(line, "=> not found") {
			miss = append(miss, strings.TrimSpace(strings.TrimSuffix(line, "=> not found")))
		}
	}
	return miss
}

func missingLibs(exe string) []string {
	out, err := exec.Command("ldd", exe).Output()
	if err != nil && len(out) == 0 {
		return nil // no ldd: let Chrome itself report problems
	}
	return parseMissing(string(out))
}

func ensureLibs(exe string, progress func(string)) error {
	miss := missingLibs(exe)
	if len(miss) == 0 {
		return nil
	}
	progress("Chrome needs system libraries that are missing: " + strings.Join(miss, ", "))
	var pm *pkgManager
	for i := range pkgManagers {
		if _, err := exec.LookPath(pkgManagers[i].bin); err == nil {
			pm = &pkgManagers[i]
			break
		}
	}
	if pm == nil {
		return errors.New("install them with your package manager, then run gpttui again")
	}
	argv := append(append([]string{}, pm.install...), pm.pkgs...)
	if os.Geteuid() != 0 {
		argv = append([]string{"sudo"}, argv...)
	}
	cmdline := strings.Join(argv, " ")
	// GPTTUI_YES=1 answers yes, for scripted installs.
	if os.Getenv("GPTTUI_YES") == "1" {
		progress("installing them: " + cmdline)
	} else {
		if fi, err := os.Stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
			return fmt.Errorf("install them with:\n  %s", cmdline)
		}
		fmt.Printf("gpttui: install them now with:\n  %s\nProceed? [Y/n] ", cmdline)
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "" && a != "y" && a != "yes" {
			return fmt.Errorf("not installed; run this when ready:\n  %s", cmdline)
		}
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive") // apt: no questions
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the package install failed: %w", err)
	}
	if miss := missingLibs(exe); len(miss) > 0 {
		return errors.New("still missing after the install: " + strings.Join(miss, ", "))
	}
	return nil
}
