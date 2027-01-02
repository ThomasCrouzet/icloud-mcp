package mcptools

import (
	"context"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/photos"
)

func TestPhotosToolsDeclareOutputSchemaAndValidateResults(t *testing.T) {
	count := int64(3)
	created := "2026-07-01T10:00:00Z"
	fake := &fakePhotos{
		albums: []photos.Album{{ID: "alb-1", Title: "Trips", Kind: "album", Count: &count}},
		assets: []photos.Asset{{
			ID: "asset-1", MediaType: "image", CreatedAt: &created,
			Width: 1024, Height: 768, Favorite: false, Hidden: false,
		}},
		export: photos.Export{
			Asset: photos.Asset{
				ID: "asset-1", MediaType: "image", CreatedAt: &created,
				Width: 1024, Height: 768,
			},
			MIMEType: "image/jpeg", Bytes: 3, Width: 512, Height: 384, Downscaled: true,
			ImageBase64: "/9j/",
		},
	}
	plan := NewCapabilityPlanFromConfig(false, config.CapabilitySet{
		PhotosRead:  true,
		PhotosWrite: true,
	})
	deps := Deps{PhotosService: fake}
	srv := server.NewMCPServer("test", "0.0.0")
	names := registerPhotos(srv, deps, plan)
	if len(names) != 10 {
		t.Fatalf("registered %d photos tools, want 10", len(names))
	}

	toolsByName := make(map[string]mcp.Tool, len(names))
	for name, st := range srv.ListTools() {
		toolsByName[name] = st.Tool
	}
	for _, name := range names {
		tool, ok := toolsByName[name]
		if !ok {
			t.Fatalf("tool %s not registered", name)
		}
		wire := contractWireTool(t, tool)
		output, declared := wire["outputSchema"].(map[string]any)
		if !declared || output["type"] != "object" || len(output["properties"].(map[string]any)) == 0 {
			t.Fatalf("%s declares no object outputSchema with properties: %v", name, wire["outputSchema"])
		}
	}

	ctx := context.Background()
	cases := []struct {
		name    string
		handler server.ToolHandlerFunc
		args    map[string]any
	}{
		{"list_photo_albums", listPhotoAlbumsHandler(deps), map[string]any{"limit": 10}},
		{"search_photos", searchPhotosHandler(deps), map[string]any{"limit": 10}},
		{"get_photo_metadata", getPhotoMetadataHandler(deps), map[string]any{"id": "asset-1"}},
		{"export_photo_jpeg", exportPhotoJPEGHandler(deps), map[string]any{"id": "asset-1", "max_pixels": 512}},
		{"update_photo", updatePhotoHandler(deps), map[string]any{"id": "asset-1", "favorite": true}},
		{"create_photo_album", createPhotoAlbumHandler(deps), map[string]any{"title": "Summer"}},
		{"add_photos_to_album", addPhotosToAlbumHandler(deps), map[string]any{"id": "asset-1", "album_id": "alb-1"}},
		{"remove_photos_from_album", removePhotosFromAlbumHandler(deps), map[string]any{"id": "asset-1", "album_id": "alb-1"}},
		{"stage_photo", stagePhotoHandler(deps), map[string]any{"filename": "a.jpg", "content_type": "image/jpeg", "data": "AAAA"}},
		{"import_photo", importPhotoHandler(deps), map[string]any{"handle": testStageHandle}},
		{"import_photo", importPhotoHandler(deps), map[string]any{"handle": testStageHandle, "album_id": "alb-1"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := mcp.CallToolRequest{}
			req.Params.Name = tc.name
			req.Params.Arguments = tc.args
			res, err := tc.handler(ctx, req)
			if err != nil {
				t.Fatalf("%s returned error: %v", tc.name, err)
			}
			writeSchemaValidate(t, toolsByName[tc.name], res)
			if tc.name == "export_photo_jpeg" && len(res.Content) < 2 {
				t.Fatalf("export_photo_jpeg expected text + image content, got %d items", len(res.Content))
			}
		})
	}
}
