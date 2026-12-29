package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSend(t *testing.T) {
	var body string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/webhook/good", func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		body = r.Method + string(data)
		io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/api/webhook/unknown", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("/api/webhook/moved", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/api/webhook/good", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/api/webhook/broken", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) })
	server := httptest.NewServer(mux)
	defer server.Close()
	report := newReport(Config{HostID: "h", Interval: 10}, nil)
	if err := send(context.Background(), server.URL+"/api/webhook/good", report); err != nil {
		t.Error(err)
	}
	if !strings.HasPrefix(body, "POST{") || !strings.Contains(body, `"gpus":[]`) {
		t.Error(body)
	}
	for path, want := range map[string]string{"unknown": "doesn't accept", "moved": "redirects", "broken": "502"} {
		if err := send(context.Background(), server.URL+"/api/webhook/"+path, report); err == nil || !strings.Contains(err.Error(), want) {
			t.Error(path, err)
		}
	}
	server.Close()
	if err := send(context.Background(), server.URL+"/api/webhook/secret", report); err == nil || strings.Contains(err.Error(), "secret") {
		t.Error("closed server:", err)
	}
}
