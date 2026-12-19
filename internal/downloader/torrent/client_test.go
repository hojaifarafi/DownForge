package torrent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateMagnet(t *testing.T) {
	valid := "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=test"
	if err := ValidateMagnet(valid); err != nil {
		t.Fatalf("expected valid magnet to pass, got error: %v", err)
	}

	invalidCases := []string{
		"",
		"not-a-magnet",
		"magnet:?invalid",
		"magnet:?dn=only-name-no-hash",
	}
	for _, tc := range invalidCases {
		if err := ValidateMagnet(tc); err == nil {
			t.Fatalf("expected invalid magnet %q to fail validation", tc)
		}
	}
}

func TestValidateTorrentFile(t *testing.T) {
	if err := ValidateTorrentFile([]byte("not a bencoded torrent")); err == nil {
		t.Fatal("expected corrupt torrent bytes to fail validation")
	}
	if err := ValidateTorrentFile(nil); err == nil {
		t.Fatal("expected empty torrent bytes to fail validation")
	}
}

func TestCreateTorrentFileAndFolder(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. Single file torrent
	singleFile := filepath.Join(tmpDir, "hello.txt")
	if err := os.WriteFile(singleFile, []byte("hello downforge torrent sharing"), 0644); err != nil {
		t.Fatalf("write single file: %v", err)
	}

	created, err := CreateTorrent(singleFile, nil, "test comment", false)
	if err != nil {
		t.Fatalf("CreateTorrent(file) failed: %v", err)
	}
	if err := ValidateTorrentFile(created.Bytes); err != nil {
		t.Fatalf("generated .torrent failed validation: %v", err)
	}
	if !strings.HasPrefix(created.MagnetURI, "magnet:?xt=urn:btih:") {
		t.Fatalf("unexpected magnet URI: %q", created.MagnetURI)
	}
	if created.Name != "hello.txt" || created.TotalBytes != int64(len("hello downforge torrent sharing")) {
		t.Fatalf("unexpected name/size: %q / %d", created.Name, created.TotalBytes)
	}

	// 2. Multi-file folder torrent
	folder := filepath.Join(tmpDir, "bundle")
	_ = os.MkdirAll(filepath.Join(folder, "sub"), 0755)
	_ = os.WriteFile(filepath.Join(folder, "a.bin"), []byte("12345"), 0644)
	_ = os.WriteFile(filepath.Join(folder, "sub", "b.bin"), []byte("67890"), 0644)

	createdDir, err := CreateTorrent(folder, []string{"udp://tracker.example.org:1337/announce"}, "", true)
	if err != nil {
		t.Fatalf("CreateTorrent(folder) failed: %v", err)
	}
	if err := ValidateTorrentFile(createdDir.Bytes); err != nil {
		t.Fatalf("generated folder .torrent failed validation: %v", err)
	}
	if createdDir.Name != "bundle" || createdDir.TotalBytes != 10 || len(createdDir.Files) != 2 {
		t.Fatalf("unexpected folder torrent metadata: name=%q total=%d files=%d", createdDir.Name, createdDir.TotalBytes, len(createdDir.Files))
	}
}
