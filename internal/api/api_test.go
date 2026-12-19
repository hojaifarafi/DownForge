package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"downforge/internal/config"
	"downforge/internal/db"
	"downforge/internal/downloader"
)

func setupTestServer(t *testing.T) (*httptest.Server, string, func()) {
	t.Helper()

	tmpDir, err := os.MkdirTemp("", "downforge_api_test_*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}

	dbPath := filepath.Join(tmpDir, "test.db")
	database, err := db.InitDB(dbPath)
	if err != nil {
		os.RemoveAll(tmpDir)
		t.Fatalf("InitDB failed: %v", err)
	}

	repo := db.NewRepository(database)
	cfg := config.DefaultConfig()
	cfg.DBPath = dbPath
	cfg.DownloadDir = tmpDir
	cfg.ConfigPath = filepath.Join(tmpDir, "config.json")
	cfg.EnableDHT = false
	cfg.EnablePEX = false
	cfg.TorrentPort = 0

	wsHub := NewWSHub()
	go wsHub.Run()

	mgr, err := downloader.NewManager(cfg, repo)
	if err != nil {
		database.Close()
		os.RemoveAll(tmpDir)
		t.Fatalf("NewManager failed: %v", err)
	}

	handler := NewHandler(mgr, cfg, wsHub)
	router := SetupRouter(handler, wsHub, "")
	server := httptest.NewServer(router)

	cleanup := func() {
		server.Close()
		mgr.Stop()
		database.Close()
		os.RemoveAll(tmpDir)
	}

	return server, tmpDir, cleanup
}

func TestAPIEndpoints(t *testing.T) {
	server, _, cleanup := setupTestServer(t)
	defer cleanup()

	// 1. Test GET /api/downloads returns [] (not null) when empty
	resp, err := http.Get(server.URL + "/api/downloads")
	if err != nil {
		t.Fatalf("GET /api/downloads failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("failed to read body: %v", err)
	}
	if strings.TrimSpace(string(rawBody)) != "[]" {
		t.Fatalf("expected JSON empty array [], got %q", strings.TrimSpace(string(rawBody)))
	}

	// 2. Test GET /api/stats
	respStats, err := http.Get(server.URL + "/api/stats")
	if err != nil {
		t.Fatalf("GET /api/stats failed: %v", err)
	}
	defer respStats.Body.Close()

	if respStats.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK for stats, got %d", respStats.StatusCode)
	}

	var stats db.GlobalStats
	if err := json.NewDecoder(respStats.Body).Decode(&stats); err != nil {
		t.Fatalf("failed to decode stats: %v", err)
	}

	// 3. Test GET /api/settings
	respSettings, err := http.Get(server.URL + "/api/settings")
	if err != nil {
		t.Fatalf("GET /api/settings failed: %v", err)
	}
	defer respSettings.Body.Close()

	if respSettings.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK for settings, got %d", respSettings.StatusCode)
	}
}

func TestAPIDownloadLifecycleAndValidation(t *testing.T) {
	server, _, cleanup := setupTestServer(t)
	defer cleanup()

	payload := bytes.Repeat([]byte("downforge-data-"), 4096) // ~60KB
	fileServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Disposition", `attachment; filename="hello.bin"`)
			w.Header().Set("Content-Length", "61440")
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
		case "/missing.zip":
			http.Error(w, "not found", http.StatusNotFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer fileServer.Close()

	// 1. Fast HTTP download completes with accurate bytes and 100% progress
	addResp, err := http.Post(
		server.URL+"/api/downloads",
		"application/json",
		strings.NewReader(`{"type":"http","url":"`+fileServer.URL+`/ok"}`),
	)
	if err != nil {
		t.Fatalf("POST /api/downloads failed: %v", err)
	}
	defer addResp.Body.Close()
	if addResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", addResp.StatusCode)
	}

	var created downloader.Snapshot
	if err := json.NewDecoder(addResp.Body).Decode(&created); err != nil {
		t.Fatalf("decode created snapshot failed: %v", err)
	}

	var finalSnap downloader.Snapshot
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r, err := http.Get(server.URL + "/api/downloads/" + created.ID)
		if err != nil {
			t.Fatalf("GET download failed: %v", err)
		}
		_ = json.NewDecoder(r.Body).Decode(&finalSnap)
		r.Body.Close()
		if finalSnap.Status == db.StatusCompleted || finalSnap.Status == db.StatusError {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if finalSnap.Status != db.StatusCompleted {
		t.Fatalf("expected completed status, got %q (err: %s)", finalSnap.Status, finalSnap.ErrorMessage)
	}
	if finalSnap.Name != "hello.bin" {
		t.Fatalf("expected filename hello.bin, got %q", finalSnap.Name)
	}
	if finalSnap.DownloadedBytes != int64(len(payload)) || finalSnap.TotalBytes != int64(len(payload)) || finalSnap.Progress != 100 {
		t.Fatalf("expected 100%% progress and %d bytes, got downloaded=%d total=%d progress=%.2f",
			len(payload), finalSnap.DownloadedBytes, finalSnap.TotalBytes, finalSnap.Progress)
	}
	gotBytes, err := os.ReadFile(finalSnap.SavePath)
	if err != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("downloaded file mismatch or unreadable: err=%v len=%d", err, len(gotBytes))
	}

	// 2. HTTP 404 URL transitions to error status instead of completed
	add404, err := http.Post(
		server.URL+"/api/downloads",
		"application/json",
		strings.NewReader(`{"type":"http","url":"`+fileServer.URL+`/missing.zip"}`),
	)
	if err != nil {
		t.Fatalf("POST 404 download failed: %v", err)
	}
	var snap404 downloader.Snapshot
	_ = json.NewDecoder(add404.Body).Decode(&snap404)
	add404.Body.Close()

	var final404 downloader.Snapshot
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r, err := http.Get(server.URL + "/api/downloads/" + snap404.ID)
		if err != nil {
			t.Fatalf("GET 404 download failed: %v", err)
		}
		_ = json.NewDecoder(r.Body).Decode(&final404)
		r.Body.Close()
		if final404.Status == db.StatusCompleted || final404.Status == db.StatusError {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if final404.Status != db.StatusError {
		t.Fatalf("expected status error for HTTP 404, got %q", final404.Status)
	}
	if !strings.Contains(final404.ErrorMessage, "404") {
		t.Fatalf("expected error message to mention 404, got %q", final404.ErrorMessage)
	}

	// 3. Invalid magnet returns 400 (no panic) and leaves no orphaned DB row
	badMagnetResp, err := http.Post(
		server.URL+"/api/downloads",
		"application/json",
		strings.NewReader(`{"type":"torrent","url":"magnet:?invalid"}`),
	)
	if err != nil {
		t.Fatalf("POST invalid magnet failed: %v", err)
	}
	badMagnetResp.Body.Close()
	if badMagnetResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid magnet, got %d", badMagnetResp.StatusCode)
	}

	// 4. Corrupt .torrent multipart upload returns 400 and leaves no orphaned DB row
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("torrent", "corrupt.torrent")
	_, _ = fw.Write([]byte("not a valid torrent"))
	mw.Close()
	badTorrentResp, err := http.Post(server.URL+"/api/downloads", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatalf("POST corrupt torrent failed: %v", err)
	}
	badTorrentResp.Body.Close()
	if badTorrentResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for corrupt torrent, got %d", badTorrentResp.StatusCode)
	}

	// Verify only the 2 HTTP downloads exist (no orphaned magnet/torrent rows)
	listResp, err := http.Get(server.URL + "/api/downloads")
	if err != nil {
		t.Fatalf("GET /api/downloads failed: %v", err)
	}
	var all []*downloader.Snapshot
	_ = json.NewDecoder(listResp.Body).Decode(&all)
	listResp.Body.Close()
	if len(all) != 2 {
		t.Fatalf("expected 2 downloads in DB (no orphans), got %d", len(all))
	}

	// 5. Delete with deleteFiles=true deletes file on disk
	delReq, _ := http.NewRequest(http.MethodDelete, server.URL+"/api/downloads/"+created.ID+"?deleteFiles=true", nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE failed: %v", err)
	}
	delResp.Body.Close()
	if _, err := os.Stat(finalSnap.SavePath); !os.IsNotExist(err) {
		t.Fatalf("expected file to be deleted from disk, stat err=%v", err)
	}
}

func TestFolderEndpointsAndLastFolderPersistence(t *testing.T) {
	server, tmpDir, cleanup := setupTestServer(t)
	defer cleanup()

	// Create sample directories including a hidden one and a regular file
	subA := filepath.Join(tmpDir, "Alpha")
	subB := filepath.Join(tmpDir, "beta")
	hiddenDir := filepath.Join(tmpDir, ".hidden")
	_ = os.MkdirAll(subA, 0755)
	_ = os.MkdirAll(subB, 0755)
	_ = os.MkdirAll(hiddenDir, 0755)
	_ = os.WriteFile(filepath.Join(tmpDir, "readme.txt"), []byte("ignore"), 0644)

	// 1. GET /api/folders lists only visible directories sorted case-insensitively
	resp, err := http.Get(server.URL + "/api/folders?path=" + tmpDir)
	if err != nil {
		t.Fatalf("GET /api/folders failed: %v", err)
	}
	var listRes ListFoldersResponse
	if err := json.NewDecoder(resp.Body).Decode(&listRes); err != nil {
		t.Fatalf("decode folders response failed: %v", err)
	}
	resp.Body.Close()

	if listRes.CurrentPath != tmpDir {
		t.Fatalf("expected current_path=%q, got %q", tmpDir, listRes.CurrentPath)
	}
	if len(listRes.Folders) != 2 || listRes.Folders[0].Name != "Alpha" || listRes.Folders[1].Name != "beta" {
		t.Fatalf("expected [Alpha, beta], got %+v", listRes.Folders)
	}

	// 2. GET /api/folders?showHidden=true includes hidden directory
	respHidden, err := http.Get(server.URL + "/api/folders?path=" + tmpDir + "&showHidden=true")
	if err != nil {
		t.Fatalf("GET /api/folders showHidden failed: %v", err)
	}
	var hiddenRes ListFoldersResponse
	_ = json.NewDecoder(respHidden.Body).Decode(&hiddenRes)
	respHidden.Body.Close()
	if len(hiddenRes.Folders) != 3 {
		t.Fatalf("expected 3 folders with showHidden=true, got %d (%+v)", len(hiddenRes.Folders), hiddenRes.Folders)
	}

	// 3. POST /api/folders creates a new folder and rejects traversal names
	createBody := `{"parent_path":"` + strings.ReplaceAll(tmpDir, `\`, `\\`) + `","name":"Movies"}`
	createResp, err := http.Post(server.URL+"/api/folders", "application/json", strings.NewReader(createBody))
	if err != nil {
		t.Fatalf("POST /api/folders failed: %v", err)
	}
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", createResp.StatusCode)
	}
	var createdFolder FolderEntry
	_ = json.NewDecoder(createResp.Body).Decode(&createdFolder)
	createResp.Body.Close()

	expectedMovies := filepath.Join(tmpDir, "Movies")
	if createdFolder.Path != expectedMovies {
		t.Fatalf("expected created path %q, got %q", expectedMovies, createdFolder.Path)
	}
	if info, err := os.Stat(expectedMovies); err != nil || !info.IsDir() {
		t.Fatalf("expected created folder to exist on disk: err=%v", err)
	}

	badCreateBody := `{"parent_path":"` + strings.ReplaceAll(tmpDir, `\`, `\\`) + `","name":"../escape"}`
	badCreateResp, err := http.Post(server.URL+"/api/folders", "application/json", strings.NewReader(badCreateBody))
	if err != nil {
		t.Fatalf("POST invalid folder failed: %v", err)
	}
	badCreateResp.Body.Close()
	if badCreateResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid folder name, got %d", badCreateResp.StatusCode)
	}

	// 4. Adding a download with a custom save_dir updates default download_dir and persists to config.json
	fileServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "4")
		_, _ = w.Write([]byte("test"))
	}))
	defer fileServer.Close()

	// Invalid download should NOT change default folder
	badPayload := map[string]string{
		"type":     "torrent",
		"url":      "magnet:?invalid",
		"save_dir": subB,
	}
	badBytes, _ := json.Marshal(badPayload)
	badDlResp, err := http.Post(server.URL+"/api/downloads", "application/json", bytes.NewReader(badBytes))
	if err != nil {
		t.Fatalf("POST invalid download failed: %v", err)
	}
	badDlResp.Body.Close()

	// Valid download into Movies folder SHOULD save Movies as the new default folder
	dlPayload := map[string]string{
		"type":     "http",
		"url":      fileServer.URL + "/clip.bin",
		"save_dir": expectedMovies,
	}
	dlBytes, _ := json.Marshal(dlPayload)
	dlResp, err := http.Post(server.URL+"/api/downloads", "application/json", bytes.NewReader(dlBytes))
	if err != nil {
		t.Fatalf("POST /api/downloads failed: %v", err)
	}
	if dlResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", dlResp.StatusCode)
	}
	var snap downloader.Snapshot
	_ = json.NewDecoder(dlResp.Body).Decode(&snap)
	dlResp.Body.Close()

	if snap.CreatedAt.IsZero() {
		t.Fatalf("expected non-zero CreatedAt timestamp in download snapshot")
	}

	// Verify GET /api/settings reflects the last used folder
	settingsResp, err := http.Get(server.URL + "/api/settings")
	if err != nil {
		t.Fatalf("GET /api/settings failed: %v", err)
	}
	var updatedCfg config.Config
	_ = json.NewDecoder(settingsResp.Body).Decode(&updatedCfg)
	settingsResp.Body.Close()

	if updatedCfg.DownloadDir != expectedMovies {
		t.Fatalf("expected default download_dir to update to %q, got %q", expectedMovies, updatedCfg.DownloadDir)
	}

	// Verify persisted config.json on disk also contains the last folder
	savedData, err := os.ReadFile(filepath.Join(tmpDir, "config.json"))
	if err != nil {
		t.Fatalf("expected config.json to be persisted: %v", err)
	}
	var diskCfg config.Config
	if err := json.Unmarshal(savedData, &diskCfg); err != nil {
		t.Fatalf("failed to parse saved config.json: %v", err)
	}
	if diskCfg.DownloadDir != expectedMovies {
		t.Fatalf("expected persisted download_dir=%q, got %q", expectedMovies, diskCfg.DownloadDir)
	}
}

func TestChromeExtensionCORS(t *testing.T) {
	server, _, cleanup := setupTestServer(t)
	defer cleanup()

	req, _ := http.NewRequest(http.MethodOptions, server.URL+"/api/downloads", nil)
	req.Header.Set("Origin", "chrome-extension://abcdefghijklmnopabcdefghijklmnop")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "Content-Type")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("OPTIONS preflight failed: %v", err)
	}
	defer resp.Body.Close()

	gotOrigin := resp.Header.Get("Access-Control-Allow-Origin")
	if gotOrigin != "chrome-extension://abcdefghijklmnopabcdefghijklmnop" {
		t.Fatalf("expected Access-Control-Allow-Origin to allow chrome-extension origin, got %q", gotOrigin)
	}
}

func TestCreateShareTorrentAndSeedingControls(t *testing.T) {
	server, tmpDir, cleanup := setupTestServer(t)
	defer cleanup()

	sampleFile := filepath.Join(tmpDir, "share_me.bin")
	if err := os.WriteFile(sampleFile, bytes.Repeat([]byte("share-payload-"), 256), 0644); err != nil {
		t.Fatalf("failed to write sample file: %v", err)
	}

	// 1. Browse with includeFiles=true returns the file
	browseResp, err := http.Get(server.URL + "/api/folders?path=" + tmpDir + "&includeFiles=true")
	if err != nil {
		t.Fatalf("GET /api/folders?includeFiles=true failed: %v", err)
	}
	var browseData ListFoldersResponse
	_ = json.NewDecoder(browseResp.Body).Decode(&browseData)
	browseResp.Body.Close()

	foundFile := false
	for _, f := range browseData.Files {
		if f.Name == "share_me.bin" {
			foundFile = true
			break
		}
	}
	if !foundFile {
		t.Fatalf("expected share_me.bin in files list, got %+v", browseData.Files)
	}

	// 2. Create & share torrent from sampleFile
	createReqBody, _ := json.Marshal(map[string]any{
		"path":    sampleFile,
		"comment": "unit test share",
	})
	createResp, err := http.Post(server.URL+"/api/torrents/create", "application/json", bytes.NewReader(createReqBody))
	if err != nil {
		t.Fatalf("POST /api/torrents/create failed: %v", err)
	}
	if createResp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(createResp.Body)
		createResp.Body.Close()
		t.Fatalf("expected 201 Created, got %d: %s", createResp.StatusCode, string(body))
	}
	var shareRes downloader.ShareTorrentResult
	if err := json.NewDecoder(createResp.Body).Decode(&shareRes); err != nil {
		t.Fatalf("decode ShareTorrentResult failed: %v", err)
	}
	createResp.Body.Close()

	if shareRes.Download == nil || shareRes.Download.Status != db.StatusSeeding {
		t.Fatalf("expected shared torrent to start in seeding status, got %+v", shareRes.Download)
	}
	if !strings.HasPrefix(shareRes.MagnetURI, "magnet:?xt=urn:btih:") {
		t.Fatalf("expected valid magnet URI, got %q", shareRes.MagnetURI)
	}
	if !shareRes.Download.HasTorrentFile {
		t.Fatalf("expected HasTorrentFile=true on shared torrent snapshot")
	}

	// 3. Download generated .torrent file
	dlTorrentResp, err := http.Get(server.URL + shareRes.TorrentDownloadURL)
	if err != nil {
		t.Fatalf("GET torrent file failed: %v", err)
	}
	torrentBytes, _ := io.ReadAll(dlTorrentResp.Body)
	dlTorrentResp.Body.Close()
	if dlTorrentResp.StatusCode != http.StatusOK || len(torrentBytes) == 0 {
		t.Fatalf("expected 200 OK with .torrent bytes, got status=%d len=%d", dlTorrentResp.StatusCode, len(torrentBytes))
	}

	// 4. Turning on disable_upload in settings dynamically stops seeding (status -> completed)
	settingsPayload, _ := json.Marshal(map[string]any{
		"download_dir":        tmpDir,
		"enable_seeding":      true,
		"disable_upload":      true,
		"upload_rate_limit":   500,
		"download_rate_limit": 2000,
	})
	putReq, _ := http.NewRequest(http.MethodPut, server.URL+"/api/settings", bytes.NewReader(settingsPayload))
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil {
		t.Fatalf("PUT /api/settings failed: %v", err)
	}
	var savedCfg config.Config
	_ = json.NewDecoder(putResp.Body).Decode(&savedCfg)
	putResp.Body.Close()

	if !savedCfg.DisableUpload || savedCfg.UploadRateLimit != 500 || savedCfg.DownloadRateLimit != 2000 {
		t.Fatalf("unexpected saved settings: %+v", savedCfg)
	}

	getResp, err := http.Get(server.URL + "/api/downloads/" + shareRes.Download.ID)
	if err != nil {
		t.Fatalf("GET download after disable_upload failed: %v", err)
	}
	var afterDisable downloader.Snapshot
	_ = json.NewDecoder(getResp.Body).Decode(&afterDisable)
	getResp.Body.Close()
	if afterDisable.Status != db.StatusCompleted {
		t.Fatalf("expected seeding torrent to transition to completed when disable_upload=true, got %q", afterDisable.Status)
	}
}
