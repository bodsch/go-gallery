package web

import (
	"testing"

	"example.com/gallery/internal/config"
)

func TestMapKeyToDir(t *testing.T) {
	albums := []config.Album{
		{Key: "OctoOps", Dir: "octoops"},
		{Key: "root", Dir: "."},
		{Key: "deep", Dir: "photos/sub"},
	}
	s := &Server{cfg: config.Config{Albums: albums}}

	tests := []struct {
		name string
		rel  string
		want string
	}{
		{
			name: "key->dir mapping",
			rel:  "OctoOps/OctoOps-cutting-costs_1.webp",
			want: "octoops/OctoOps-cutting-costs_1.webp",
		},
		{
			name: "dir dot removes key segment",
			rel:  "root/a/b.jpg",
			want: "a/b.jpg",
		},
		{
			name: "unknown key unchanged",
			rel:  "Unknown/x.webp",
			want: "Unknown/x.webp",
		},
		{
			name: "nested dir prefix",
			rel:  "deep/c/d.png",
			want: "photos/sub/c/d.png",
		},
		{
			name: "no slash in rel (no key) unchanged",
			rel:  "justfile.jpg",
			want: "justfile.jpg",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := s.mapKeyToDir(tt.rel)
			if got != tt.want {
				t.Fatalf("mapKeyToDir(%q) = %q, want %q", tt.rel, got, tt.want)
			}
		})
	}
}
