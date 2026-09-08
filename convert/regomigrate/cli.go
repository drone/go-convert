// Copyright 2022 Harness, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package regomigrate

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// Main is the regomigrate CLI entrypoint. It mirrors the flag conventions
// of convert/v0tov1's own CLI: --file_path for a single policy, or
// --input_dir + --output_dir to walk a whole examples/ tree and migrate
// every pipeline.rego it finds.
func Main() {
	filePath := flag.String("file_path", "", "Single .rego policy file to migrate")
	inputDir := flag.String("input_dir", "", "Input directory to recursively migrate (e.g. policy-mgmt/examples)")
	outputDir := flag.String("output_dir", "", "Output directory for migrated files")
	pattern := flag.String("pattern", "*.rego", "Glob pattern (matched against the file name) for files to migrate in --input_dir mode")
	targetFlag := flag.String("target", "dual", `Migration target: "dual" keeps v0 support alongside v1 in one file (default), "v1" rewrites in place and drops v0 support entirely`)
	flag.Parse()

	var target Target
	switch *targetFlag {
	case "dual":
		target = TargetDual
	case "v1":
		target = TargetV1Only
	default:
		log.Fatalf(`Invalid --target %q: must be "dual" or "v1"`, *targetFlag)
	}

	flagsSet := 0
	if *filePath != "" {
		flagsSet++
	}
	if *inputDir != "" || *outputDir != "" {
		flagsSet++
	}
	if flagsSet != 1 {
		log.Fatalf("Usage: %s --file_path <file.rego> OR --input_dir <dir> --output_dir <dir>\n", os.Args[0])
	}
	if (*inputDir != "" && *outputDir == "") || (*inputDir == "" && *outputDir != "") {
		log.Fatalf("Both --input_dir and --output_dir must be specified together\n")
	}

	if *filePath != "" {
		migrateSingleFile(*filePath, target)
		return
	}
	migrateRecursiveDirectory(*inputDir, *outputDir, *pattern, target)
}

func migrateSingleFile(inputPath string, target Target) {
	if _, err := os.Stat(inputPath); os.IsNotExist(err) {
		log.Fatalf("File does not exist: %s", inputPath)
	}

	src, err := os.ReadFile(inputPath)
	if err != nil {
		log.Fatalf("Failed to read %s: %v", inputPath, err)
	}

	out, report := MigrateSource(inputPath, string(src), target)

	ext := filepath.Ext(inputPath)
	suffix := "_dual"
	if target == TargetV1Only {
		suffix = "_v1"
	}
	outputPath := strings.TrimSuffix(inputPath, ext) + suffix + ext
	if err := os.WriteFile(outputPath, []byte(out), 0o644); err != nil {
		log.Fatalf("Failed to write %s: %v", outputPath, err)
	}

	fmt.Printf("Migrated %s -> %s\n", inputPath, outputPath)
	fmt.Print(report.String())
}

func migrateRecursiveDirectory(inputDir, outputDir, pattern string, target Target) {
	if _, err := os.Stat(inputDir); os.IsNotExist(err) {
		log.Fatalf("Input directory does not exist: %s", inputDir)
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		log.Fatalf("Failed to create output directory %s: %v", outputDir, err)
	}

	migrated := 0
	skipped := 0
	var reports []*Report

	err := filepath.Walk(inputDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			log.Printf("Error accessing path %s: %v", path, err)
			return nil
		}
		if info.IsDir() {
			return nil
		}
		if ok, _ := filepath.Match(pattern, info.Name()); !ok {
			return nil
		}

		relPath, err := filepath.Rel(inputDir, path)
		if err != nil {
			log.Printf("Failed to get relative path for %s: %v", path, err)
			skipped++
			return nil
		}
		outPath := filepath.Join(outputDir, relPath)
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			log.Printf("Failed to create output subdirectory for %s: %v", outPath, err)
			skipped++
			return nil
		}

		src, err := os.ReadFile(path)
		if err != nil {
			log.Printf("Skipping %s: failed to read: %v", path, err)
			skipped++
			return nil
		}

		out, report := MigrateSource(path, string(src), target)
		if err := os.WriteFile(outPath, []byte(out), 0o644); err != nil {
			log.Printf("Skipping %s: failed to write %s: %v", path, outPath, err)
			skipped++
			return nil
		}

		log.Printf("Migrated %s -> %s", path, outPath)
		reports = append(reports, report)
		migrated++
		return nil
	})
	if err != nil {
		log.Fatalf("Failed to walk input directory: %v", err)
	}

	fmt.Println()
	for _, r := range reports {
		fmt.Print(r.String())
	}

	log.Printf("\nMigration complete:\n")
	log.Printf("  Input directory:  %s\n", inputDir)
	log.Printf("  Output directory: %s\n", outputDir)
	log.Printf("  Migrated: %d file(s)\n", migrated)
	log.Printf("  Skipped:  %d file(s)\n", skipped)
}
