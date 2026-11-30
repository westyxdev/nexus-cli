package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/westyxdev/nexus-cli/internal/envbuild"
	"github.com/westyxdev/nexus-cli/internal/projectconfig"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
)

func twoServiceFile() (wxfile.File, []wxfile.Resource) {
	f := wxfile.File{Services: []wxfile.Service{{Name: "payments", ID: "s-1"}, {Name: "worker", ID: "s-2"}}}
	resources := []wxfile.Resource{
		{Kind: "config", Key: "LOG_LEVEL", Service: "payments", Value: "debug"},
		{Kind: "config", Key: "LOG_LEVEL", Service: "worker", Value: "error"},
		{Kind: "secret", Key: "QUEUE_TOKEN", Service: "worker", Value: "t"},
	}
	return f, resources
}

func TestDevRunScriptResources(t *testing.T) {
	f, resources := twoServiceFile()

	tests := []struct {
		name    string
		service string
		want    []string
	}{
		{name: "by name", service: "payments", want: []string{"payments/LOG_LEVEL"}},
		{name: "by id", service: "s-2", want: []string{"worker/LOG_LEVEL", "worker/QUEUE_TOKEN"}},
		{name: "a script that names no service gets everything", service: "", want: []string{"payments/LOG_LEVEL", "worker/LOG_LEVEL", "worker/QUEUE_TOKEN"}},
		{name: "a service the file does not know gets everything", service: "ghost", want: []string{"payments/LOG_LEVEL", "worker/LOG_LEVEL", "worker/QUEUE_TOKEN"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := devRunScriptResources(f, projectconfig.Script{Service: tt.service}, resources)
			names := make([]string, 0, len(got))
			for _, r := range got {
				names = append(names, r.Service+"/"+r.Key)
			}
			assert.Equal(t, tt.want, names)
		})
	}
}

func TestDevRunScriptResources_SameKeyInTwoServicesNoLongerCollides(t *testing.T) {
	f, resources := twoServiceFile()
	_, err := envbuild.Build(resources)
	require.Error(t, err, "the two services collide when both are injected")

	_, err = envbuild.Build(devRunScriptResources(f, projectconfig.Script{Service: "payments"}, resources))
	require.NoError(t, err)
}
