package projectdetect_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/projectdetect"
)

func layout(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const devScripts = `{"scripts":{"dev":"vite","start":"vite preview"}}`

func TestDetect(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  projectdetect.Project
	}{
		{
			name: "empty directory",
			want: projectdetect.Project{},
		},
		{
			name:  "node with npm lockfile prefers dev",
			files: map[string]string{"package.json": devScripts, "package-lock.json": "{}"},
			want:  projectdetect.Project{Stack: "node", PackageManager: "npm", Command: "npm run dev"},
		},
		{
			name:  "node with bun.lock falls back to start",
			files: map[string]string{"package.json": `{"scripts":{"start":"node ."}}`, "bun.lock": ""},
			want:  projectdetect.Project{Stack: "node", PackageManager: "bun", Command: "bun run start"},
		},
		{
			name:  "node with bun.lockb",
			files: map[string]string{"package.json": devScripts, "bun.lockb": ""},
			want:  projectdetect.Project{Stack: "node", PackageManager: "bun", Command: "bun run dev"},
		},
		{
			name:  "node with pnpm lockfile",
			files: map[string]string{"package.json": devScripts, "pnpm-lock.yaml": ""},
			want:  projectdetect.Project{Stack: "node", PackageManager: "pnpm", Command: "pnpm run dev"},
		},
		{
			name:  "node with yarn lockfile",
			files: map[string]string{"package.json": devScripts, "yarn.lock": ""},
			want:  projectdetect.Project{Stack: "node", PackageManager: "yarn", Command: "yarn run dev"},
		},
		{
			name: "packageManager field wins over a lockfile",
			files: map[string]string{
				"package.json":      `{"packageManager":"pnpm@9.1.0","scripts":{"dev":"vite"}}`,
				"package-lock.json": "{}",
			},
			want: projectdetect.Project{Stack: "node", PackageManager: "pnpm", Command: "pnpm run dev"},
		},
		{
			name: "unknown packageManager falls back to the lockfile",
			files: map[string]string{
				"package.json": `{"packageManager":"rm -rf x@1","scripts":{"dev":"vite"}}`,
				"yarn.lock":    "",
			},
			want: projectdetect.Project{Stack: "node", PackageManager: "yarn", Command: "yarn run dev"},
		},
		{
			name: "two lockfiles without packageManager is ambiguous",
			files: map[string]string{
				"package.json": devScripts, "package-lock.json": "{}", "bun.lock": "",
			},
			want: projectdetect.Project{
				Stack:     "node",
				Ambiguity: "several lockfiles (bun.lock, package-lock.json) and no packageManager field in package.json",
			},
		},
		{
			name:  "no lockfile defaults to npm",
			files: map[string]string{"package.json": devScripts},
			want:  projectdetect.Project{Stack: "node", PackageManager: "npm", Command: "npm run dev"},
		},
		{
			name:  "neither dev nor start script is ambiguous",
			files: map[string]string{"package.json": `{"scripts":{"build":"tsc"}}`, "package-lock.json": "{}"},
			want: projectdetect.Project{
				Stack: "node", PackageManager: "npm",
				Ambiguity: `package.json has neither a "dev" nor a "start" script`,
			},
		},
		{
			name: "angular",
			files: map[string]string{
				"package.json": `{"scripts":{"start":"ng serve"}}`, "package-lock.json": "{}", "angular.json": "{}",
			},
			want: projectdetect.Project{
				Stack: "node", PackageManager: "npm", Command: "npm run start",
				Framework: projectdetect.FrameworkAngular, FrameworkConfig: "angular.json",
			},
		},
		{
			name: "next by config file",
			files: map[string]string{
				"package.json": devScripts, "package-lock.json": "{}", "next.config.mjs": "",
			},
			want: projectdetect.Project{
				Stack: "node", PackageManager: "npm", Command: "npm run dev",
				Framework: projectdetect.FrameworkNext, FrameworkConfig: "next.config.mjs",
			},
		},
		{
			name: "next by dependency",
			files: map[string]string{
				"package.json": `{"scripts":{"dev":"next dev"},"dependencies":{"next":"15.0.0"}}`,
			},
			want: projectdetect.Project{
				Stack: "node", PackageManager: "npm", Command: "npm run dev", Framework: projectdetect.FrameworkNext,
			},
		},
		{
			name: "vite by config file",
			files: map[string]string{
				"package.json": devScripts, "package-lock.json": "{}", "vite.config.ts": "",
			},
			want: projectdetect.Project{
				Stack: "node", PackageManager: "npm", Command: "npm run dev",
				Framework: projectdetect.FrameworkVite, FrameworkConfig: "vite.config.ts",
			},
		},
		{
			name: "vite by dev dependency",
			files: map[string]string{
				"package.json": `{"scripts":{"dev":"vite"},"devDependencies":{"vite":"^7.0.0"}}`,
			},
			want: projectdetect.Project{
				Stack: "node", PackageManager: "npm", Command: "npm run dev", Framework: projectdetect.FrameworkVite,
			},
		},
		{
			name: "expo with metro config js",
			files: map[string]string{
				"package.json":    `{"scripts":{"start":"expo start"},"dependencies":{"expo":"~52.0.0","react-native":"0.76.0"}}`,
				"metro.config.js": "",
			},
			want: projectdetect.Project{
				Stack: "node", PackageManager: "npm", Command: "npm run start",
				Framework: projectdetect.FrameworkExpo, FrameworkConfig: "metro.config.js",
			},
		},
		{
			name: "react native with metro config ts",
			files: map[string]string{
				"package.json":    `{"scripts":{"start":"react-native start"},"dependencies":{"react-native":"0.76.0"}}`,
				"metro.config.ts": "",
			},
			want: projectdetect.Project{
				Stack: "node", PackageManager: "npm", Command: "npm run start",
				Framework: projectdetect.FrameworkReactNative, FrameworkConfig: "metro.config.ts",
			},
		},
		{
			name: "metro config only detects react native",
			files: map[string]string{
				"package.json":     `{"scripts":{"start":"metro start"}}`,
				"metro.config.cjs": "",
			},
			want: projectdetect.Project{
				Stack: "node", PackageManager: "npm", Command: "npm run start",
				Framework: projectdetect.FrameworkReactNative, FrameworkConfig: "metro.config.cjs",
			},
		},
		{
			name: "vite config wins over react-native dependency when no metro config exists",
			files: map[string]string{
				"package.json":   `{"scripts":{"dev":"vite"},"dependencies":{"react-native":"0.76.0"},"devDependencies":{"vite":"^7.0.0"}}`,
				"vite.config.ts": "",
			},
			want: projectdetect.Project{
				Stack: "node", PackageManager: "npm", Command: "npm run dev",
				Framework: projectdetect.FrameworkVite, FrameworkConfig: "vite.config.ts",
			},
		},
		{
			name:  "go",
			files: map[string]string{"go.mod": "module x\n"},
			want:  projectdetect.Project{Stack: "go", Command: "go run ."},
		},
		{
			name:  "rust",
			files: map[string]string{"Cargo.toml": ""},
			want:  projectdetect.Project{Stack: "rust", Command: "cargo run"},
		},
		{
			name:  "dotnet with one project",
			files: map[string]string{"Api.csproj": ""},
			want:  projectdetect.Project{Stack: "dotnet", Command: "dotnet run"},
		},
		{
			name:  "dotnet with several projects",
			files: map[string]string{"Api.csproj": "", "Worker.csproj": ""},
			want: projectdetect.Project{
				Stack: "dotnet", Ambiguity: "several project files (Api.csproj, Worker.csproj)",
			},
		},
		{
			name:  "maven spring boot with wrapper",
			files: map[string]string{"pom.xml": "<artifactId>spring-boot-starter</artifactId>", "mvnw": ""},
			want:  projectdetect.Project{Stack: "maven", Command: "./mvnw spring-boot:run"},
		},
		{
			name:  "maven without spring boot",
			files: map[string]string{"pom.xml": "<project/>"},
			want: projectdetect.Project{
				Stack: "maven", Ambiguity: "pom.xml is not a Spring Boot project with a Maven wrapper (mvnw)",
			},
		},
		{
			name:  "gradle spring boot",
			files: map[string]string{"build.gradle.kts": `id("org.springframework.boot")`},
			want:  projectdetect.Project{Stack: "gradle", Command: "./gradlew bootRun"},
		},
		{
			name:  "gradle application",
			files: map[string]string{"build.gradle": "plugins { id 'application' }"},
			want:  projectdetect.Project{Stack: "gradle", Command: "./gradlew run"},
		},
		{
			name:  "laravel",
			files: map[string]string{"artisan": "", "composer.json": "{}"},
			want:  projectdetect.Project{Stack: "php", Command: "php artisan serve"},
		},
		{
			name:  "composer only",
			files: map[string]string{"composer.json": "{}"},
			want:  projectdetect.Project{Stack: "php", Ambiguity: "composer.json has no standard run command"},
		},
		{
			name:  "django",
			files: map[string]string{"manage.py": "", "pyproject.toml": ""},
			want:  projectdetect.Project{Stack: "python", Command: "python manage.py runserver"},
		},
		{
			name:  "python without manage.py",
			files: map[string]string{"requirements.txt": ""},
			want: projectdetect.Project{
				Stack: "python", Ambiguity: "a Python project has no standard run command",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := projectdetect.Detect(layout(t, tt.files))
			if err != nil {
				t.Fatalf("Detect: %v", err)
			}
			if got != tt.want {
				t.Errorf("Detect =\n %+v\nwant\n %+v", got, tt.want)
			}
		})
	}
}

func TestDetect_InvalidPackageJSON(t *testing.T) {
	_, err := projectdetect.Detect(layout(t, map[string]string{"package.json": "{"}))
	if err == nil {
		t.Fatal("Detect: want an error for an unparsable package.json")
	}
}

func TestDetectForKind_BreaksTiesByServiceKind(t *testing.T) {
	t.Run("mobile prefers expo over vite.config.ts", func(t *testing.T) {
		dir := layout(t, map[string]string{
			"package.json":   `{"scripts":{"start":"expo start"},"dependencies":{"expo":"~52.0.0"}}`,
			"vite.config.ts": "",
		})
		got, err := projectdetect.DetectForKind(dir, "mobile")
		if err != nil {
			t.Fatal(err)
		}
		if got.Framework != projectdetect.FrameworkExpo {
			t.Fatalf("got %q, want %q", got.Framework, projectdetect.FrameworkExpo)
		}
	})
	t.Run("frontend prefers vite over metro.config.js", func(t *testing.T) {
		dir := layout(t, map[string]string{
			"package.json":    `{"scripts":{"dev":"vite"},"dependencies":{"react-native":"0.76.0"},"devDependencies":{"vite":"^7.0.0"}}`,
			"vite.config.ts":  "",
			"metro.config.js": "",
		})
		got, err := projectdetect.DetectForKind(dir, "frontend")
		if err != nil {
			t.Fatal(err)
		}
		if got.Framework != projectdetect.FrameworkVite || got.FrameworkConfig != "vite.config.ts" {
			t.Fatalf("got (%q, %q), want (vite, vite.config.ts)", got.Framework, got.FrameworkConfig)
		}
	})
}
