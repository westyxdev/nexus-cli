package projectconfig_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/projectconfig"
)

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("writeFile: %v", err)
	}
	return path
}

// --- Parse ---

func TestParse_BothFields(t *testing.T) {
	path := writeFile(t, t.TempDir(), "config", "workspace {\n  tenant  = \"acme\"\n  project = \"backend\"\n}\n")
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Tenant != "acme" {
		t.Errorf("Tenant = %q, want %q", got.Tenant, "acme")
	}
	if got.Project != "backend" {
		t.Errorf("Project = %q, want %q", got.Project, "backend")
	}
}

func TestParse_AllThreeFields(t *testing.T) {
	path := writeFile(t, t.TempDir(), "config", "workspace {\n  tenant  = \"acme\"\n  project = \"backend\"\n  environment = \"prod\"\n}\n")
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Environment != "prod" {
		t.Errorf("Environment = %q, want %q", got.Environment, "prod")
	}
}

func TestParse_NoEnvironment_DefaultsEmpty(t *testing.T) {
	path := writeFile(t, t.TempDir(), "config", "workspace {\n  tenant  = \"acme\"\n  project = \"backend\"\n}\n")
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Environment != "" {
		t.Errorf("Environment = %q, want empty", got.Environment)
	}
}

func TestParse_OnlyTenant(t *testing.T) {
	path := writeFile(t, t.TempDir(), "config", "workspace {\n  tenant = \"acme\"\n}\n")
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Tenant != "acme" {
		t.Errorf("Tenant = %q, want %q", got.Tenant, "acme")
	}
	if got.Project != "" {
		t.Errorf("Project = %q, want empty", got.Project)
	}
}

func TestParse_WorkspaceBlockAbsentReturnsEmpty(t *testing.T) {
	path := writeFile(t, t.TempDir(), "config", "run {\n  default_script = \"start\"\n}\n")
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Tenant != "" || got.Project != "" {
		t.Errorf("expected empty Config, got %+v", got)
	}
}

func TestParse_FileNotFoundReturnsError(t *testing.T) {
	_, err := projectconfig.Parse(filepath.Join(t.TempDir(), "nonexistent"))
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestParse_CommentsAndBlankLinesIgnored(t *testing.T) {
	content := "# top comment\n\nworkspace {\n  # inline comment\n  tenant  = \"acme\"\n\n  project = \"backend\"\n}\n"
	path := writeFile(t, t.TempDir(), "config", content)
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Tenant != "acme" || got.Project != "backend" {
		t.Errorf("got %+v, want {acme backend}", got)
	}
}

func TestParse_OtherBlocksIgnored(t *testing.T) {
	content := "workspace {\n  tenant  = \"acme\"\n  project = \"backend\"\n}\n\nrun {\n  default_script = \"start\"\n}\n\nscript \"start\" {\n  command = \"go run main.go\"\n}\n"
	path := writeFile(t, t.TempDir(), "config", content)
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Tenant != "acme" || got.Project != "backend" {
		t.Errorf("got %+v, want {acme backend}", got)
	}
}

// --- Write ---

func TestWrite_UpdatesBothFields(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "config", "workspace {\n  tenant  = \"old\"\n  project = \"old-project\"\n}\n")

	if err := projectconfig.Write(path, projectconfig.Config{Tenant: "acme", Project: "backend"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("Parse after Write: %v", err)
	}
	if got.Tenant != "acme" || got.Project != "backend" {
		t.Errorf("got %+v, want {acme backend}", got)
	}
}

func TestWrite_InsertsAbsentTenantField(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "config", "workspace {\n  project = \"backend\"\n}\n")

	if err := projectconfig.Write(path, projectconfig.Config{Tenant: "acme", Project: "backend"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, _ := projectconfig.Parse(path)
	if got.Tenant != "acme" {
		t.Errorf("Tenant = %q, want %q", got.Tenant, "acme")
	}
}

func TestWrite_InsertsAbsentProjectField(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "config", "workspace {\n  tenant = \"acme\"\n}\n")

	if err := projectconfig.Write(path, projectconfig.Config{Tenant: "acme", Project: "payments"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, _ := projectconfig.Parse(path)
	if got.Project != "payments" {
		t.Errorf("Project = %q, want %q", got.Project, "payments")
	}
}

func TestWrite_WorkspaceBlockAbsentReturnsError(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "config", "run {\n  default_script = \"start\"\n}\n")

	err := projectconfig.Write(path, projectconfig.Config{Tenant: "acme", Project: "backend"})
	if err == nil {
		t.Fatal("expected error when workspace block is absent")
	}
	if !strings.Contains(err.Error(), "no workspace block") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestWrite_PreservesContentOutsideWorkspaceBlock(t *testing.T) {
	content := "workspace {\n  tenant  = \"old\"\n  project = \"old\"\n}\n\nscript \"start\" {\n  command = \"go run main.go\"\n}\n"
	dir := t.TempDir()
	path := writeFile(t, dir, "config", content)

	if err := projectconfig.Write(path, projectconfig.Config{Tenant: "acme", Project: "backend"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "script \"start\"") {
		t.Errorf("script block was not preserved:\n%s", string(raw))
	}
	if !strings.Contains(string(raw), "go run main.go") {
		t.Errorf("script command was not preserved:\n%s", string(raw))
	}
}

func TestWrite_PreservesContentBeforeWorkspaceBlock(t *testing.T) {
	content := "# project config\n\nworkspace {\n  tenant  = \"old\"\n  project = \"old\"\n}\n"
	dir := t.TempDir()
	path := writeFile(t, dir, "config", content)

	if err := projectconfig.Write(path, projectconfig.Config{Tenant: "acme", Project: "backend"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	raw, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(raw), "# project config") {
		t.Errorf("leading comment was not preserved:\n%s", string(raw))
	}
}

func TestWrite_ParseRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "config", "workspace {\n  tenant  = \"old\"\n  project = \"old\"\n}\n")

	want := projectconfig.Config{Tenant: "new-tenant", Project: "new-project"}
	if err := projectconfig.Write(path, want); err != nil {
		t.Fatalf("Write: %v", err)
	}

	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.Tenant != want.Tenant || got.Project != want.Project {
		t.Errorf("round-trip: got %+v, want %+v", got, want)
	}
}

func TestWrite_EmitsAlignedFormat(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "config", "workspace {\n  tenant = \"x\"\n  project = \"y\"\n}\n")

	if err := projectconfig.Write(path, projectconfig.Config{Tenant: "acme", Project: "backend"}); err != nil {
		t.Fatalf("Write: %v", err)
	}

	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `tenant  = "acme"`) {
		t.Errorf("expected aligned tenant line, got:\n%s", string(raw))
	}
	if !strings.Contains(string(raw), `project = "backend"`) {
		t.Errorf("expected aligned project line, got:\n%s", string(raw))
	}
}

func TestWrite_EnvironmentRoundTrips(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "config", "workspace {\n  tenant = \"x\"\n}\n")

	want := projectconfig.Config{Tenant: "acme", Project: "backend", Environment: "prod"}
	if err := projectconfig.Write(path, want); err != nil {
		t.Fatalf("Write: %v", err)
	}

	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.Environment != "prod" {
		t.Errorf("Environment = %q, want %q", got.Environment, "prod")
	}
}

func TestWrite_OmitsEnvironmentWhenEmpty(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "config", "workspace {\n  tenant = \"x\"\n}\n")

	if err := projectconfig.Write(path, projectconfig.Config{Tenant: "acme", Project: "backend"}); err != nil {
		t.Fatalf("Write: %v", err)
	}

	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "environment") {
		t.Errorf("expected no environment line, got:\n%s", string(raw))
	}
}

// --- run {} and script {} parsing ---

func TestParse_RunBlock_DefaultScript(t *testing.T) {
	content := "workspace {\n  tenant = \"acme\"\n  project = \"backend\"\n}\n\nrun {\n  default_script = \"start\"\n}\n"
	path := writeFile(t, t.TempDir(), "config", content)
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.DefaultScript != "start" {
		t.Errorf("DefaultScript = %q, want %q", got.DefaultScript, "start")
	}
}

func TestParse_RunBlockAbsent_DefaultScriptEmpty(t *testing.T) {
	path := writeFile(t, t.TempDir(), "config", "workspace {\n  tenant = \"acme\"\n  project = \"backend\"\n}\n")
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.DefaultScript != "" {
		t.Errorf("DefaultScript = %q, want empty", got.DefaultScript)
	}
	if len(got.Scripts) != 0 {
		t.Errorf("Scripts = %v, want empty", got.Scripts)
	}
}

func TestParse_RunBlockPresentNoDefaultScript(t *testing.T) {
	content := "workspace {\n  tenant = \"acme\"\n}\n\nrun {\n}\n"
	path := writeFile(t, t.TempDir(), "config", content)
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.DefaultScript != "" {
		t.Errorf("DefaultScript = %q, want empty", got.DefaultScript)
	}
}

func TestParse_ScriptWithProfile(t *testing.T) {
	content := "workspace {\n  tenant = \"acme\"\n}\n\nscript \"dev\" {\n  command = \"go run main.go\"\n  profile = \"other-dev\"\n}\n"
	path := writeFile(t, t.TempDir(), "config", content)
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s, ok := got.Scripts["dev"]
	if !ok {
		t.Fatal("expected script \"dev\" to be present")
	}
	if s.Command != "go run main.go" {
		t.Errorf("Command = %q, want %q", s.Command, "go run main.go")
	}
	if s.Profile != "other-dev" {
		t.Errorf("Profile = %q, want %q", s.Profile, "other-dev")
	}
}

func TestParse_ScriptWithoutProfile(t *testing.T) {
	content := "workspace {\n  tenant = \"acme\"\n}\n\nscript \"start\" {\n  command = \"go run .\"\n}\n"
	path := writeFile(t, t.TempDir(), "config", content)
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s, ok := got.Scripts["start"]
	if !ok {
		t.Fatal("expected script \"start\" to be present")
	}
	if s.Command != "go run ." {
		t.Errorf("Command = %q, want %q", s.Command, "go run .")
	}
	if s.Profile != "" {
		t.Errorf("Profile = %q, want empty", s.Profile)
	}
}

func TestParse_MultipleScripts(t *testing.T) {
	content := "workspace {\n  tenant = \"acme\"\n}\n\nrun {\n  default_script = \"start\"\n}\n\nscript \"start\" {\n  command = \"go run .\"\n}\n\nscript \"debug\" {\n  command = \"dlv debug .\"\n  profile = \"debug\"\n}\n"
	path := writeFile(t, t.TempDir(), "config", content)
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Scripts) != 2 {
		t.Errorf("len(Scripts) = %d, want 2", len(got.Scripts))
	}
	if got.Scripts["start"].Command != "go run ." {
		t.Errorf("start command = %q, want %q", got.Scripts["start"].Command, "go run .")
	}
	if got.Scripts["debug"].Profile != "debug" {
		t.Errorf("debug profile = %q, want %q", got.Scripts["debug"].Profile, "debug")
	}
	if got.DefaultScript != "start" {
		t.Errorf("DefaultScript = %q, want %q", got.DefaultScript, "start")
	}
}

// Several services in one repository are several scripts, each naming its own.
func TestParse_ScriptsNameTheirService(t *testing.T) {
	content := "workspace {\n  tenant = \"acme\"\n}\n\n" +
		"script \"api\" {\n  command = \"dotnet run --project Api\"\n  service = \"website-api\"\n}\n\n" +
		"script \"worker\" {\n  command = \"dotnet run --project Worker\"\n  service = \"0d0d95a8-91ee-453f-80b1-275cb0e3fa10\"\n}\n\n" +
		"script \"lint\" {\n  command = \"dotnet format\"\n}\n"
	got, err := projectconfig.Parse(writeFile(t, t.TempDir(), "config", content))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for name, want := range map[string]string{
		"api": "website-api", "worker": "0d0d95a8-91ee-453f-80b1-275cb0e3fa10", "lint": "",
	} {
		if got.Scripts[name].Service != want {
			t.Errorf("script %q Service = %q, want %q", name, got.Scripts[name].Service, want)
		}
	}
}

// --- Ensure / Render: creating the file no command used to create ---

func TestEnsure_CreatesTheFileAndDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".westyx", "config")
	want := projectconfig.Config{
		Tenant: "acme", Project: "backend", Environment: "develop",
		DefaultScript: "api",
		Scripts: map[string]projectconfig.Script{
			"api":    {Command: `node -e "require('./server')"`, Service: "website-api"},
			"worker": {Command: "FOO=bar node worker.js", Profile: "worker", Service: "0d0d95a8-91ee-453f-80b1-275cb0e3fa10"},
		},
	}
	if err := projectconfig.Ensure(path, want); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.Tenant != want.Tenant || got.Project != want.Project || got.Environment != want.Environment || got.DefaultScript != want.DefaultScript {
		t.Errorf("workspace/run did not round-trip: %+v", got)
	}
	for name, sc := range want.Scripts {
		if got.Scripts[name] != sc {
			t.Errorf("script %q = %+v, want %+v", name, got.Scripts[name], sc)
		}
	}
}

// A command quoting its own arguments, an '=' inside a value and a Windows path
// must all survive a write and a read.
func TestRender_ValuesRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	values := []string{`sh -c "echo \"hi\""`, "KEY=a=b cmd", `C:\new\tools\run.exe`, `"leading and trailing"`}
	scripts := map[string]projectconfig.Script{}
	for i, v := range values {
		scripts[string(rune('a'+i))] = projectconfig.Script{Command: v}
	}
	if err := projectconfig.Ensure(path, projectconfig.Config{Tenant: "t", Scripts: scripts}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for name, sc := range scripts {
		if got.Scripts[name].Command != sc.Command {
			t.Errorf("command %q came back as %q", sc.Command, got.Scripts[name].Command)
		}
	}
}

func TestRender_RefusesALineBreak(t *testing.T) {
	if _, err := projectconfig.Render(projectconfig.Config{Tenant: "a\nb"}); err == nil {
		t.Fatal("a line break cannot be represented in a line-based file")
	}
}

// A rewrite of an existing file touches only the workspace block.
func TestEnsure_ExistingFileKeepsScriptsAndComments(t *testing.T) {
	content := "# team notes\nworkspace {\n  tenant  = \"old\"\n}\n\nscript \"start\" {\n  command = \"go run .\"\n  service = \"website\"\n}\n"
	path := writeFile(t, t.TempDir(), "config", content)
	if err := projectconfig.Ensure(path, projectconfig.Config{Tenant: "new", Project: "p"}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "# team notes") {
		t.Error("the comment was lost")
	}
	got, _ := projectconfig.Parse(path)
	if got.Tenant != "new" || got.Scripts["start"].Service != "website" {
		t.Errorf("got %+v", got)
	}
}

// A hand-written file with scripts but no workspace block gains one on top,
// where Write would have refused it.
func TestEnsure_FileWithoutWorkspaceGainsOne(t *testing.T) {
	content := "script \"start\" {\n  command = \"go run .\"\n}\n"
	path := writeFile(t, t.TempDir(), "config", content)
	if err := projectconfig.Ensure(path, projectconfig.Config{Tenant: "acme"}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	got, _ := projectconfig.Parse(path)
	if got.Tenant != "acme" || got.Scripts["start"].Command != "go run ." {
		t.Errorf("got %+v", got)
	}
}

// --- the name comment is read back for display ---

func TestParse_NamesRoundTripThroughTheComment(t *testing.T) {
	rendered, err := projectconfig.Render(projectconfig.Config{
		Tenant: "t-1", Project: "p-1", TenantName: "Gao", ProjectName: "example.com",
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	got, err := projectconfig.Parse(writeFile(t, t.TempDir(), "config", rendered))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.TenantName != "Gao" || got.ProjectName != "example.com" {
		t.Errorf("names = %q, %q", got.TenantName, got.ProjectName)
	}
	if got.Tenant != "t-1" || got.Project != "p-1" {
		t.Errorf("the ids still come from the block: %q, %q", got.Tenant, got.Project)
	}
}

func TestParse_NameCommentVariants(t *testing.T) {
	cases := map[string]struct{ comment, tenant, project string }{
		"project only":        {"# workspace: project backend", "", "backend"},
		"tenant only":         {"# workspace: tenant Acme", "Acme", ""},
		"an ordinary comment": {"# managed by westyx", "", ""},
		"an unknown label":    {"# workspace: team Core", "", ""},
		"no comment":          {"", "", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			content := tc.comment + "\nworkspace {\n  tenant = \"t-1\"\n}\n"
			got, err := projectconfig.Parse(writeFile(t, t.TempDir(), "config", content))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if got.TenantName != tc.tenant || got.ProjectName != tc.project {
				t.Errorf("names = %q, %q; want %q, %q", got.TenantName, got.ProjectName, tc.tenant, tc.project)
			}
		})
	}
}

// --- AddScript ---

const workspaceOnly = "workspace {\n  tenant  = \"acme\"\n  project = \"web\"\n}\n"

func TestAddScript_AddsScriptAndDefault(t *testing.T) {
	path := writeFile(t, t.TempDir(), "config", workspaceOnly)
	sc := projectconfig.Script{Command: `npm run dev -- --host "0.0.0.0"`, Service: "web"}
	added, err := projectconfig.AddScript(path, "dev", sc, true)
	if err != nil || !added {
		t.Fatalf("AddScript = %v, %v; want true, nil", added, err)
	}
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.Scripts["dev"] != sc {
		t.Errorf("script = %+v, want %+v", got.Scripts["dev"], sc)
	}
	if got.DefaultScript != "dev" || got.Tenant != "acme" {
		t.Errorf("DefaultScript = %q, Tenant = %q", got.DefaultScript, got.Tenant)
	}
}

func TestAddScript_ExistingScriptLeavesFileUntouched(t *testing.T) {
	content := workspaceOnly + "\nscript \"dev\" {\n  command = \"go run .\"\n}\n"
	path := writeFile(t, t.TempDir(), "config", content)
	added, err := projectconfig.AddScript(path, "dev", projectconfig.Script{Command: "npm run dev"}, true)
	if err != nil || added {
		t.Fatalf("AddScript = %v, %v; want false, nil", added, err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != content {
		t.Errorf("file changed:\n%s", after)
	}
}

func TestAddScript_KeepsTheExistingRunBlock(t *testing.T) {
	path := writeFile(t, t.TempDir(), "config", workspaceOnly+"\nrun {\n  default_script = \"api\"\n}\n")
	if _, err := projectconfig.AddScript(path, "dev", projectconfig.Script{Command: "npm run dev"}, true); err != nil {
		t.Fatalf("AddScript: %v", err)
	}
	after, _ := os.ReadFile(path)
	if n := strings.Count(string(after), "run {"); n != 1 {
		t.Errorf("run blocks = %d, want 1:\n%s", n, after)
	}
	got, _ := projectconfig.Parse(path)
	if got.DefaultScript != "api" || got.Scripts["dev"].Command != "npm run dev" {
		t.Errorf("DefaultScript = %q, scripts = %+v", got.DefaultScript, got.Scripts)
	}
}

func TestAddScript_WithoutDefaultAddsNoRunBlock(t *testing.T) {
	path := writeFile(t, t.TempDir(), "config", workspaceOnly)
	if _, err := projectconfig.AddScript(path, "dev", projectconfig.Script{Command: "npm run dev"}, false); err != nil {
		t.Fatalf("AddScript: %v", err)
	}
	got, _ := projectconfig.Parse(path)
	if got.HasRunBlock {
		t.Error("a run block was added")
	}
}

func TestAddScript_RefusesALineBreak(t *testing.T) {
	path := writeFile(t, t.TempDir(), "config", workspaceOnly)
	if _, err := projectconfig.AddScript(path, "dev", projectconfig.Script{Command: "a\nb"}, true); err == nil {
		t.Fatal("AddScript: want an error for a line break")
	}
	after, _ := os.ReadFile(path)
	if string(after) != workspaceOnly {
		t.Errorf("file changed:\n%s", after)
	}
}

func TestEnsure_PersistsWorkspaceServiceAndPreservesScripts(t *testing.T) {
	existing := `workspace {
  tenant  = "t-1"
  project = "p-1"
}

run {
  default_script = "api"
}

script "api" {
  command = "go run ."
  service = "backend-api"
}
`
	path := writeFile(t, t.TempDir(), "config", existing)
	updated := projectconfig.Config{
		Tenant:      "t-1",
		Project:     "p-1",
		Environment: "develop",
		Service:     "arcade-api",
	}
	if err := projectconfig.Ensure(path, updated); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	got, err := projectconfig.Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.Service != "arcade-api" || got.Environment != "develop" {
		t.Errorf("workspace = {env:%q service:%q}, want {develop arcade-api}", got.Environment, got.Service)
	}
	if got.DefaultScript != "api" || got.Scripts["api"].Command != "go run ." || got.Scripts["api"].Service != "backend-api" {
		t.Errorf("existing run/script blocks lost: %+v", got)
	}
}
