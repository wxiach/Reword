//go:build ignore

package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

type syncTarget struct {
	path    string
	pattern *regexp.Regexp
	replace func(ver string) string
}

var (
	semverRe = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-(?:beta|rc)\.\d+)?$`)
	targets  = []syncTarget{
		{
			path:    "main.go",
			pattern: regexp.MustCompile(`(appVersion\s*=\s*")([^"]+)(")`),
			replace: func(ver string) string { return `${1}` + ver + `${3}` },
		},
		{
			path:    "internal/uiapp/settings.go",
			pattern: regexp.MustCompile(`(defaultAppVersion\s*=\s*")([^"]+)(")`),
			replace: func(ver string) string { return `${1}` + ver + `${3}` },
		},
		{
			path:    "scripts/package-macos.sh",
			pattern: regexp.MustCompile(`(VERSION="\$\{VERSION:-)([^}]+)(\}")`),
			replace: func(ver string) string { return `${1}` + ver + `${3}` },
		},
		{
			path:    "scripts/package-windows.ps1",
			pattern: regexp.MustCompile(`(\$Version\s*=\s*")([^"]+)(")`),
			replace: func(ver string) string { return `${1}` + ver + `${3}` },
		},
		{
			path:    "tools/genicons/main.go",
			pattern: regexp.MustCompile(`(defaultAppVersion\s*=\s*")([^"]+)(")`),
			replace: func(ver string) string { return `${1}` + ver + `${3}` },
		},
	}
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	switch os.Args[1] {
	case "--print":
		ver, err := checkAll("")
		if err != nil {
			fatalf("%v", err)
		}
		fmt.Println(ver)
	case "--check":
		want := ""
		if len(os.Args) >= 3 {
			want = strings.TrimPrefix(strings.TrimSpace(os.Args[2]), "v")
			if !semverRe.MatchString(want) {
				fatalf("invalid version/tag %q (expected X.Y.Z or vX.Y.Z)", os.Args[2])
			}
		}
		ver, err := checkAll(want)
		if err != nil {
			fatalf("%v", err)
		}
		fmt.Printf("ok: all %d targets match %s\n", len(targets), ver)
	default:
		if len(os.Args) != 2 {
			usage()
			os.Exit(2)
		}
		ver := strings.TrimPrefix(strings.TrimSpace(os.Args[1]), "v")
		if !semverRe.MatchString(ver) {
			fatalf("invalid version %q (expected X.Y.Z)", os.Args[1])
		}
		if err := updateAll(ver); err != nil {
			fatalf("%v", err)
		}
		fmt.Printf("updated %d targets to %s\n", len(targets), ver)
	}
}

func checkAll(want string) (string, error) {
	resolved := want
	for _, t := range targets {
		raw, err := os.ReadFile(t.path)
		if err != nil {
			return "", fmt.Errorf("read %s: %w", t.path, err)
		}
		m := t.pattern.FindSubmatch(raw)
		if len(m) != 4 {
			return "", fmt.Errorf("version pattern not found in %s", t.path)
		}
		got := string(m[2])
		if !semverRe.MatchString(got) {
			return "", fmt.Errorf("invalid version %q in %s", got, t.path)
		}
		if resolved == "" {
			resolved = got
		} else if got != resolved {
			return "", fmt.Errorf("version mismatch in %s: got %s, want %s", t.path, got, resolved)
		}
	}
	return resolved, nil
}

func updateAll(ver string) error {
	type pending struct {
		path string
		data []byte
		perm os.FileMode
	}
	var updates []pending
	for _, t := range targets {
		info, err := os.Stat(t.path)
		if err != nil {
			return fmt.Errorf("stat %s: %w", t.path, err)
		}
		raw, err := os.ReadFile(t.path)
		if err != nil {
			return fmt.Errorf("read %s: %w", t.path, err)
		}
		if !t.pattern.Match(raw) {
			return fmt.Errorf("version pattern not found in %s", t.path)
		}
		next := t.pattern.ReplaceAll(raw, []byte(t.replace(ver)))
		updates = append(updates, pending{path: t.path, data: next, perm: info.Mode().Perm()})
	}
	for _, u := range updates {
		if err := os.WriteFile(u.path, u.data, u.perm); err != nil {
			return fmt.Errorf("write %s: %w", u.path, err)
		}
	}
	return nil
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: go run scripts/version.go <X.Y.Z> | --check [vX.Y.Z] | --print")
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "version error: "+format+"\n", args...)
	os.Exit(1)
}
