package web

import (
	"io/fs"
	"testing"
)

func TestStaticEmbedsIndexHTML(t *testing.T) {
	data, err := fs.ReadFile(Static, "static/index.html")
	if err != nil {
		t.Fatalf("static/index.html is not embedded: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("embedded static/index.html is empty")
	}
}
