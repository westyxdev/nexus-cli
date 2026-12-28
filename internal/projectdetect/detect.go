// Package projectdetect recognises a project's stack, its default run command and its JS
// framework (browser or React Native / Expo) from the files in one directory.
package projectdetect

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Framework is a JS framework whose dev server needs the /__westyx proxy.
type Framework string

const (
	FrameworkNone        Framework = ""
	FrameworkAngular     Framework = "angular"
	FrameworkVite        Framework = "vite"
	FrameworkNext        Framework = "next"
	FrameworkExpo        Framework = "expo"
	FrameworkReactNative Framework = "react-native"
)

// The stacks Detect recognises.
const (
	StackNode   = "node"
	StackGo     = "go"
	StackRust   = "rust"
	StackDotnet = "dotnet"
	StackMaven  = "maven"
	StackGradle = "gradle"
	StackPHP    = "php"
	StackPython = "python"
)

// Project is what Detect found in a directory.
type Project struct {
	Stack           string // "node", "go", "rust", "dotnet", "maven", "gradle", "php", "python", or ""
	PackageManager  string // node only: "npm", "pnpm", "yarn", "bun"
	Command         string // the default run command, "" when there is no unambiguous one
	Framework       Framework
	FrameworkConfig string // path of vite.config.* / next.config.* / angular.json / metro.config.*, relative to dir
	Ambiguity       string // why Command is empty although the stack is known, for the user
}

type detector func(dir string) (Project, bool, error)

// Detect reads dir only (never its parents) and never executes anything.
func Detect(dir string) (Project, error) {
	return DetectForKind(dir, "")
}

// DetectForKind behaves like Detect but prefers JS frameworks matching service kind
// ("frontend" or "mobile") when a repo contains configs or dependencies for both.
func DetectForKind(dir, kind string) (Project, error) {
	for _, d := range []func(string, string) (Project, bool, error){
		detectNode,
		func(d, _ string) (Project, bool, error) { return detectGo(d) },
		func(d, _ string) (Project, bool, error) { return detectRust(d) },
		func(d, _ string) (Project, bool, error) { return detectDotnet(d) },
		func(d, _ string) (Project, bool, error) { return detectMaven(d) },
		func(d, _ string) (Project, bool, error) { return detectGradle(d) },
		func(d, _ string) (Project, bool, error) { return detectPHP(d) },
		func(d, _ string) (Project, bool, error) { return detectPython(d) },
	} {
		p, ok, err := d(dir, kind)
		if err != nil || ok {
			return p, err
		}
	}
	return Project{}, nil
}

type packageJSON struct {
	PackageManager  string            `json:"packageManager"`
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

var lockfiles = []struct{ file, manager string }{
	{"bun.lock", "bun"},
	{"bun.lockb", "bun"},
	{"package-lock.json", "npm"},
	{"pnpm-lock.yaml", "pnpm"},
	{"yarn.lock", "yarn"},
}

// knownManagers bounds the packageManager field, whose value becomes part of a command.
var knownManagers = []string{"bun", "npm", "pnpm", "yarn"}

func detectNode(dir, kind string) (Project, bool, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return Project{}, false, nil
	}
	if err != nil {
		return Project{}, false, err
	}
	var pkg packageJSON
	if err := json.Unmarshal(raw, &pkg); err != nil {
		return Project{}, false, fmt.Errorf("package.json: %w", err)
	}
	p := Project{Stack: StackNode}
	p.Framework, p.FrameworkConfig = nodeFramework(dir, pkg, kind)
	p.PackageManager, p.Ambiguity = packageManager(dir, pkg)
	if p.Ambiguity != "" {
		return p, true, nil
	}
	switch {
	case pkg.Scripts["dev"] != "":
		p.Command = p.PackageManager + " run dev"
	case pkg.Scripts["start"] != "":
		p.Command = p.PackageManager + " run start"
	default:
		p.Ambiguity = `package.json has neither a "dev" nor a "start" script`
	}
	return p, true, nil
}

func packageManager(dir string, pkg packageJSON) (manager, ambiguity string) {
	if name, _, _ := strings.Cut(pkg.PackageManager, "@"); slices.Contains(knownManagers, name) {
		return name, ""
	}
	var found []string
	for _, l := range lockfiles {
		if exists(dir, l.file) {
			found = append(found, l.file)
			manager = l.manager
		}
	}
	switch len(found) {
	case 0:
		return "npm", ""
	case 1:
		return manager, ""
	default:
		return "", fmt.Sprintf("several lockfiles (%s) and no packageManager field in package.json", strings.Join(found, ", "))
	}
}

func nodeFramework(dir string, pkg packageJSON, kind string) (Framework, string) {
	metro := firstExisting(dir, "metro.config", "js", "cjs", "mjs", "ts")
	if kind == "mobile" {
		if hasDependency(pkg, "expo") {
			return FrameworkExpo, metro
		}
		if hasDependency(pkg, "react-native") || metro != "" {
			return FrameworkReactNative, metro
		}
		return FrameworkNone, ""
	}
	if exists(dir, "angular.json") {
		return FrameworkAngular, "angular.json"
	}
	if f := firstExisting(dir, "next.config", "js", "mjs", "ts"); f != "" || hasDependency(pkg, "next") {
		return FrameworkNext, f
	}
	if kind != "frontend" && metro != "" {
		if hasDependency(pkg, "expo") {
			return FrameworkExpo, metro
		}
		return FrameworkReactNative, metro
	}
	if f := firstExisting(dir, "vite.config", "js", "mjs", "ts", "mts", "cjs"); f != "" {
		return FrameworkVite, f
	}
	if kind != "frontend" {
		if hasDependency(pkg, "expo") {
			return FrameworkExpo, ""
		}
		if hasDependency(pkg, "react-native") {
			return FrameworkReactNative, ""
		}
	}
	if hasDependency(pkg, "vite") {
		return FrameworkVite, ""
	}
	return FrameworkNone, ""
}

func hasDependency(pkg packageJSON, name string) bool {
	_, dep := pkg.Dependencies[name]
	_, devDep := pkg.DevDependencies[name]
	return dep || devDep
}

func detectGo(dir string) (Project, bool, error) {
	return single(dir, "go.mod", Project{Stack: StackGo, Command: "go run ."})
}

func detectRust(dir string) (Project, bool, error) {
	return single(dir, "Cargo.toml", Project{Stack: StackRust, Command: "cargo run"})
}

func detectDotnet(dir string) (Project, bool, error) {
	projects, err := filepath.Glob(filepath.Join(dir, "*.csproj"))
	if err != nil || len(projects) == 0 {
		return Project{}, false, err
	}
	if len(projects) > 1 {
		names := make([]string, len(projects))
		for i, p := range projects {
			names[i] = filepath.Base(p)
		}
		slices.Sort(names)
		return Project{Stack: StackDotnet, Ambiguity: fmt.Sprintf("several project files (%s)", strings.Join(names, ", "))}, true, nil
	}
	return Project{Stack: StackDotnet, Command: "dotnet run"}, true, nil
}

func detectMaven(dir string) (Project, bool, error) {
	pom, ok, err := readOptional(dir, "pom.xml")
	if err != nil || !ok {
		return Project{}, false, err
	}
	if strings.Contains(pom, "spring-boot") && exists(dir, "mvnw") {
		return Project{Stack: StackMaven, Command: "./mvnw spring-boot:run"}, true, nil
	}
	return Project{Stack: StackMaven, Ambiguity: "pom.xml is not a Spring Boot project with a Maven wrapper (mvnw)"}, true, nil
}

func detectGradle(dir string) (Project, bool, error) {
	for _, name := range []string{"build.gradle.kts", "build.gradle"} {
		build, ok, err := readOptional(dir, name)
		if err != nil {
			return Project{}, false, err
		}
		if !ok {
			continue
		}
		if strings.Contains(build, "org.springframework.boot") {
			return Project{Stack: StackGradle, Command: "./gradlew bootRun"}, true, nil
		}
		return Project{Stack: StackGradle, Command: "./gradlew run"}, true, nil
	}
	return Project{}, false, nil
}

func detectPHP(dir string) (Project, bool, error) {
	if exists(dir, "artisan") {
		return Project{Stack: StackPHP, Command: "php artisan serve"}, true, nil
	}
	return single(dir, "composer.json", Project{Stack: StackPHP, Ambiguity: "composer.json has no standard run command"})
}

func detectPython(dir string) (Project, bool, error) {
	if exists(dir, "manage.py") {
		return Project{Stack: StackPython, Command: "python manage.py runserver"}, true, nil
	}
	if exists(dir, "pyproject.toml") || exists(dir, "requirements.txt") {
		return Project{Stack: StackPython, Ambiguity: "a Python project has no standard run command"}, true, nil
	}
	return Project{}, false, nil
}

func single(dir, marker string, p Project) (Project, bool, error) {
	if exists(dir, marker) {
		return p, true, nil
	}
	return Project{}, false, nil
}

func exists(dir, name string) bool {
	info, err := os.Stat(filepath.Join(dir, name))
	return err == nil && !info.IsDir()
}

func firstExisting(dir, base string, exts ...string) string {
	for _, ext := range exts {
		if name := base + "." + ext; exists(dir, name) {
			return name
		}
	}
	return ""
}

func readOptional(dir, name string) (string, bool, error) {
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(raw), true, nil
}
