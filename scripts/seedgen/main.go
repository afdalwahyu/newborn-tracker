// Command seedgen renders seed/reference_seed.sql and seed/SHA256SUMS from the
// seed/*.json files. With -check it verifies the committed artifacts match and
// exits non-zero on drift without writing anything.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/afdalwahyu/newborn-tracker/internal/seedgen"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "seedgen: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	check := flag.Bool("check", false, "verify generated files match without writing")
	dir := flag.String("dir", "seed", "seed directory containing the JSON files")
	flag.Parse()

	data, err := seedgen.Load(*dir)
	if err != nil {
		return fmt.Errorf("load seed data: %w", err)
	}
	sqlBytes, err := seedgen.Render(data)
	if err != nil {
		return fmt.Errorf("render seed SQL: %w", err)
	}
	manifest, err := seedgen.Manifest(*dir)
	if err != nil {
		return fmt.Errorf("build manifest: %w", err)
	}

	sqlPath := filepath.Join(*dir, "reference_seed.sql")
	manifestPath := filepath.Join(*dir, "SHA256SUMS")

	if *check {
		var problems []string
		if err := checkFile(sqlPath, sqlBytes); err != nil {
			problems = append(problems, err.Error())
		}
		if err := checkFile(manifestPath, manifest); err != nil {
			problems = append(problems, err.Error())
		}
		if len(problems) > 0 {
			return fmt.Errorf("drift detected:\n  %s", strings.Join(problems, "\n  "))
		}
		fmt.Printf("seedgen: OK (%s and %s match regeneration)\n", sqlPath, manifestPath)
		return nil
	}

	if err := os.WriteFile(sqlPath, sqlBytes, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", sqlPath, err)
	}
	if err := os.WriteFile(manifestPath, manifest, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", manifestPath, err)
	}
	fmt.Printf("seedgen: wrote %s (%d bytes) and %s\n", sqlPath, len(sqlBytes), manifestPath)
	return nil
}

func checkFile(path string, want []byte) error {
	got, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if bytes.Equal(got, want) {
		return nil
	}
	return fmt.Errorf("%s is out of date (on disk %d bytes, regenerated %d bytes; %s)",
		path, len(got), len(want), firstDiff(got, want))
}

func firstDiff(a, b []byte) string {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	line := 1
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return fmt.Sprintf("first difference at byte %d, line %d", i, line)
		}
		if a[i] == '\n' {
			line++
		}
	}
	return fmt.Sprintf("prefix matches; length differs at line %d", line)
}
