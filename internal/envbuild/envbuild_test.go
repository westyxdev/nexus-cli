package envbuild_test

import (
	"strings"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/envbuild"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
)

func TestBuild_EmptyInputReturnsEmpty(t *testing.T) {
	out, err := envbuild.Build(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 0 {
		t.Errorf("expected empty slice, got %v", out)
	}
}

func TestBuild_DotsBecomUnderscores(t *testing.T) {
	resources := []wxfile.Resource{
		{Kind: wxfile.Config, Key: "max.retries", Value: "3"},
	}
	out, err := envbuild.Build(resources)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 1 || out[0] != "MAX_RETRIES=3" {
		t.Errorf("got %v, want [MAX_RETRIES=3]", out)
	}
}

func TestBuild_HyphensBecomUnderscores(t *testing.T) {
	resources := []wxfile.Resource{
		{Kind: wxfile.Config, Key: "db-host", Value: "localhost"},
	}
	out, err := envbuild.Build(resources)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 1 || out[0] != "DB_HOST=localhost" {
		t.Errorf("got %v, want [DB_HOST=localhost]", out)
	}
}

func TestBuild_KeysUppercased(t *testing.T) {
	resources := []wxfile.Resource{
		{Kind: wxfile.Config, Key: "dbPassword", Value: "secret"},
	}
	out, err := envbuild.Build(resources)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 1 || out[0] != "DBPASSWORD=secret" {
		t.Errorf("got %v, want [DBPASSWORD=secret]", out)
	}
}

func TestBuild_MixedTransformation(t *testing.T) {
	resources := []wxfile.Resource{
		{Kind: wxfile.Config, Key: "my.db-host", Value: "db.example.com"},
	}
	out, err := envbuild.Build(resources)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 1 || out[0] != "MY_DB_HOST=db.example.com" {
		t.Errorf("got %v, want [MY_DB_HOST=db.example.com]", out)
	}
}

func TestBuild_FlagResourcesProduceStringBooleans(t *testing.T) {
	resources := []wxfile.Resource{
		{Kind: wxfile.Flag, Key: "feature_x", Value: "true"},
		{Kind: wxfile.Flag, Key: "feature_y", Value: "false"},
	}
	out, err := envbuild.Build(resources)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 entries, got %d: %v", len(out), out)
	}
	if out[0] != "FEATURE_X=true" {
		t.Errorf("got %q, want %q", out[0], "FEATURE_X=true")
	}
	if out[1] != "FEATURE_Y=false" {
		t.Errorf("got %q, want %q", out[1], "FEATURE_Y=false")
	}
}

func TestBuild_SecretValuePassedThrough(t *testing.T) {
	resources := []wxfile.Resource{
		{Kind: wxfile.Secret, Key: "stripe_key", Value: "sk_live_abc"},
	}
	out, err := envbuild.Build(resources)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 1 || out[0] != "STRIPE_KEY=sk_live_abc" {
		t.Errorf("got %v, want [STRIPE_KEY=sk_live_abc]", out)
	}
}

func TestBuild_CollisionReturnsError(t *testing.T) {
	resources := []wxfile.Resource{
		{Kind: wxfile.Config, Key: "max.retries", Value: "3"},
		{Kind: wxfile.Config, Key: "max-retries", Value: "5"},
	}
	_, err := envbuild.Build(resources)
	if err == nil {
		t.Fatal("expected collision error, got nil")
	}
	if !strings.Contains(err.Error(), "max.retries") || !strings.Contains(err.Error(), "max-retries") || !strings.Contains(err.Error(), "MAX_RETRIES") {
		t.Errorf("error message should name both source keys and the transformed key, got: %v", err)
	}
}

func TestBuild_NoCollisionBetweenDistinctKeys(t *testing.T) {
	resources := []wxfile.Resource{
		{Kind: wxfile.Config, Key: "db_host", Value: "localhost"},
		{Kind: wxfile.Config, Key: "db_port", Value: "5432"},
	}
	out, err := envbuild.Build(resources)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 2 {
		t.Errorf("expected 2 pairs, got %d: %v", len(out), out)
	}
}

func TestBuild_OutputIsKeyEqualsValue(t *testing.T) {
	resources := []wxfile.Resource{
		{Kind: wxfile.Config, Key: "app_name", Value: "my-service"},
	}
	out, err := envbuild.Build(resources)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 1 || out[0] != "APP_NAME=my-service" {
		t.Errorf("got %v, want [APP_NAME=my-service]", out)
	}
}
