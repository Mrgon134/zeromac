package asc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestListAndEnableBundleIDCapabilities(t *testing.T) {
	var posted map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/bundleIds/BID1/bundleIdCapabilities":
			if r.URL.Query().Get("limit") != "200" {
				t.Errorf("limit = %q", r.URL.Query().Get("limit"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{
				map[string]any{"type": "bundleIdCapabilities", "id": "CAP1", "attributes": map[string]any{"capabilityType": "PUSH_NOTIFICATIONS"}},
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/bundleIdCapabilities":
			_ = json.NewDecoder(r.Body).Decode(&posted)
			w.WriteHeader(201)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"type": "bundleIdCapabilities", "id": "CAP2",
				"attributes": map[string]any{"capabilityType": "ICLOUD"},
			}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	key, _ := testKey(t)
	c := NewClient(srv.URL, "KID", "ISS", key)
	list, err := c.ListBundleIDCapabilities(context.Background(), "BID1")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].CapabilityType != "PUSH_NOTIFICATIONS" || list[0].ID != "CAP1" {
		t.Fatalf("list = %+v", list)
	}

	got, err := c.EnableBundleIDCapability(context.Background(), "BID1", CapabilityICloud, ICloudCloudKitSettings())
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "CAP2" || got.CapabilityType != "ICLOUD" {
		t.Fatalf("enabled = %+v", got)
	}
	data := posted["data"].(map[string]any)
	if data["type"] != "bundleIdCapabilities" {
		t.Fatalf("type = %v", data["type"])
	}
	attrs := data["attributes"].(map[string]any)
	if attrs["capabilityType"] != "ICLOUD" {
		t.Fatalf("capabilityType = %v", attrs["capabilityType"])
	}
	settings := attrs["settings"].([]any)
	s0 := settings[0].(map[string]any)
	if s0["key"] != "ICLOUD_VERSION" {
		t.Fatalf("settings = %v", settings)
	}
	opt := s0["options"].([]any)[0].(map[string]any)
	if opt["key"] != "XCODE_6" || opt["enabled"] != true {
		t.Fatalf("option = %v", opt)
	}
	rel := data["relationships"].(map[string]any)["bundleId"].(map[string]any)["data"].(map[string]any)
	if rel["id"] != "BID1" || rel["type"] != "bundleIds" {
		t.Fatalf("relationship = %v", rel)
	}
}

func TestEnableBundleIDCapabilityOmitsEmptySettings(t *testing.T) {
	var posted map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&posted)
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
			"type": "bundleIdCapabilities", "id": "CAP3",
			"attributes": map[string]any{"capabilityType": "PUSH_NOTIFICATIONS"},
		}})
	}))
	defer srv.Close()
	key, _ := testKey(t)
	c := NewClient(srv.URL, "KID", "ISS", key)
	if _, err := c.EnableBundleIDCapability(context.Background(), "BID1", CapabilityPushNotifications, nil); err != nil {
		t.Fatal(err)
	}
	attrs := posted["data"].(map[string]any)["attributes"].(map[string]any)
	if _, ok := attrs["settings"]; ok {
		t.Fatalf("settings should be omitted: %v", attrs)
	}
}
