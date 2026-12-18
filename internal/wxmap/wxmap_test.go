package wxmap_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
	"github.com/westyxdev/nexus-cli/internal/wxmap"
)

func TestResources(t *testing.T) {
	got := wxmap.Resources("payments", []api.Resource{
		{Kind: "secret", Key: "stripe_key", Value: "sk_live", ServiceID: "s-1"},
	})
	assert.Equal(t, []wxfile.Resource{
		{Kind: wxfile.Secret, Key: "stripe_key", Service: "payments", Value: "sk_live"},
	}, got)
}

func TestResources_MixedKindsPreserveOrder(t *testing.T) {
	got := wxmap.Resources("svc", []api.Resource{
		{Kind: "config", Key: "log_level", Value: "info"},
		{Kind: "flag", Key: "new_checkout", Value: "true"},
		{Kind: "secret", Key: "db_pw", Value: "s3cret"},
	})
	assert.Equal(t, []wxfile.Resource{
		{Kind: wxfile.Config, Key: "log_level", Service: "svc", Value: "info"},
		{Kind: wxfile.Flag, Key: "new_checkout", Service: "svc", Value: "true"},
		{Kind: wxfile.Secret, Key: "db_pw", Service: "svc", Value: "s3cret"},
	}, got)
}

func TestService(t *testing.T) {
	tests := []struct {
		name string
		in   api.Service
		want wxfile.Service
	}{
		{
			"backend service",
			api.Service{ID: "s-1", Name: "payments", Kind: "backend"},
			wxfile.Service{Name: "payments", ID: "s-1", Type: "backend"},
		},
		{
			"umbrella service collapses Kind to umbrella",
			api.Service{ID: "s-2", Name: "shared", Kind: "backend", IsUmbrella: true},
			wxfile.Service{Name: "shared", ID: "s-2", Type: "umbrella"},
		},
		{
			"frontend service preserves Kind",
			api.Service{ID: "s-3", Name: "web", Kind: "frontend"},
			wxfile.Service{Name: "web", ID: "s-3", Type: "frontend"},
		},
		{
			"mobile service preserves Kind",
			api.Service{ID: "s-4", Name: "ios", Kind: "mobile"},
			wxfile.Service{Name: "ios", ID: "s-4", Type: "mobile"},
		},
		{
			"mobile umbrella collapses Kind to umbrella",
			api.Service{ID: "s-5", Name: "mobile-shared", Kind: "mobile", IsUmbrella: true},
			wxfile.Service{Name: "mobile-shared", ID: "s-5", Type: "umbrella"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := wxmap.Service(tt.in)
			assert.Equal(t, tt.want, got)
		})
	}
}
