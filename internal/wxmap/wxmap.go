// Package wxmap translates Nexus API DTOs into .wx file structs.
//
// It owns two rules: how an api.Service's Kind + IsUmbrella collapses into a
// single wxfile.Service.Type string, and how a service-scoped api.Resource
// list becomes a flat []wxfile.Resource keyed by service name.
package wxmap

import (
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
)

// Resources maps an api.Resource list scoped to a single service into the
// flat []wxfile.Resource shape the .wx file uses. svcName is stamped onto
// each output entry's Service field - api.Resource carries only ServiceID.
func Resources(svcName string, rs []api.Resource) []wxfile.Resource {
	out := make([]wxfile.Resource, 0, len(rs))
	for _, r := range rs {
		out = append(out, wxfile.Resource{
			Kind:    wxfile.ResourceType(r.Kind),
			Key:     r.Key,
			Service: svcName,
			Value:   r.Value,
			NotSet:  r.NotSet,
		})
	}
	return out
}

// Service maps an api.Service into the wxfile representation. Umbrella
// services collapse to type "umbrella" regardless of their Kind.
func Service(s api.Service) wxfile.Service {
	t := s.Kind
	if s.IsUmbrella {
		t = "umbrella"
	}
	return wxfile.Service{
		Name: s.Name,
		ID:   s.ID,
		Type: t,
	}
}
