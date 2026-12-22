package mcptools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/ThomasCrouzet/icloud-mcp/internal/photos"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// locationPhotos records whether a call reached the helper and what it asked.
type locationPhotos struct {
	fakePhotos
	calls    int
	location bool
}

func (f *locationPhotos) Search(_ context.Context, args photos.SearchArgs) (photos.SearchResult, error) {
	f.calls++
	f.location = args.IncludeLocation
	return photos.SearchResult{}, nil
}

func (f *locationPhotos) Asset(_ context.Context, id string, includeLocation bool) (photos.Asset, error) {
	f.calls++
	f.location = includeLocation
	return photos.Asset{ID: id}, nil
}

// The model chooses include_location, so the argument is not a consent. Only
// the operator switch lets a location leave the Mac.
func TestPhotoLocationNeedsTheOperatorSwitch(t *testing.T) {
	tools := map[string]map[string]any{
		"search_photos":      {},
		"get_photo_metadata": {"id": "ASSET/1"},
	}
	for name, base := range tools {
		for _, tc := range []struct {
			label            string
			enabled, request bool
			refused          bool
		}{
			{"off and requested", false, true, true},
			{"off and not requested", false, false, false},
			{"on and requested", true, true, false},
			{"on and not requested", true, false, false},
		} {
			t.Run(name+"/"+tc.label, func(t *testing.T) {
				fake := &locationPhotos{}
				deps := Deps{PhotosService: fake, PhotosLocation: tc.enabled, Redactor: security.NewRedactor("x")}
				handler := searchPhotosHandler(deps)
				if name == "get_photo_metadata" {
					handler = getPhotoMetadataHandler(deps)
				}
				args := map[string]any{"include_location": tc.request}
				for key, value := range base {
					args[key] = value
				}
				result, err := handler(context.Background(), mcp.CallToolRequest{Params: mcp.CallToolParams{Name: name, Arguments: args}})
				if err != nil {
					t.Fatal(err)
				}
				if result.IsError != tc.refused {
					t.Fatalf("IsError = %v, want %v", result.IsError, tc.refused)
				}
				if !tc.refused {
					if fake.calls != 1 || fake.location != tc.request {
						t.Fatalf("calls = %d, location = %v", fake.calls, fake.location)
					}
					return
				}
				if fake.calls != 0 {
					t.Fatal("a refused request reached the helper")
				}
				encoded, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range []string{"authorization", "location_not_enabled", "ICLOUD_MCP_PHOTOS_LOCATION"} {
					if !strings.Contains(string(encoded), want) {
						t.Errorf("the refusal does not name %s: %s", want, encoded)
					}
				}
			})
		}
	}
}
