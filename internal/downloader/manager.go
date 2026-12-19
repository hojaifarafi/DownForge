package downloader

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"downforge/internal/config"
	"downforge/internal/db"
	downHttp "downforge/internal/downloader/http"
	downTorrent "downforge/internal/downloader/torrent"
)

// BroadcastFunc is invoked when an event or progress update should be sent over WebSocket
type BroadcastFunc func(event string, payload any)

// ShareTorrentResult is returned when creating a shareable torrent from a local file/folder
type ShareTorrentResult struct {
	Download           *Snapshot `json:"download"`
	MagnetURI          string    `json:"magnet_uri"`
	InfoHash           string    `json:"info_hash"`
	TorrentDownloadURL string    `json:"torrent_download_url"`
}

// Manager coordinates HTTP and Torrent downloads with the database
type Manager struct {
	cfg           *config.Config
	repo          *db.Repository
	torrentEngine *downTorrent.Engine
	httpTasks     map[string]*downHttp.Task
	torrentTasks  map[string]*downTorrent.Task
	mu            sync.RWMutex
	broadcasters  []BroadcastFunc
	bMu           sync.RWMutex
	ctx           context.Context
	cancel        context.CancelFunc
}

// NewManager initializes the download manager
func NewManager(cfg *config.Config, repo *db.Repository) (*Manager, error) {
	tEngine, err := downTorrent.NewEngine(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize torrent engine: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	m := &Manager{
		cfg:           cfg,
		repo:          repo,
		torrentEngine: tEngine,
		httpTasks:     make(map[string]*downHttp.Task),
		torrentTasks:  make(map[string]*downTorrent.Task),
		ctx:           ctx,
		cancel:        cancel,
	}

	return m, nil
}

func (m *Manager) torrentsDir() string {
	dir := filepath.Join(filepath.Dir(m.cfg.DBPath), "torrents")
	_ = os.MkdirAll(dir, 0755)
	return dir
}

func (m *Manager) torrentFilePath(id string) string {
	return filepath.Join(m.torrentsDir(), id+".torrent")
}

func (m *Manager) hasSavedTorrentFile(id string) bool {
	if _, err := os.Stat(m.torrentFilePath(id)); err == nil {
		return true
	}
	return false
}

func (m *Manager) saveTorrentFileBytes(id string, data []byte) {
	if len(data) == 0 {
		return
	}
	_ = os.WriteFile(m.torrentFilePath(id), data, 0644)
}

func (m *Manager) shouldSeed() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.EnableSeeding && !m.cfg.DisableUpload
}

// ApplyConfig applies updated runtime configuration (rate limits, seeding, no-upload) without restart
func (m *Manager) ApplyConfig(cfg *config.Config) {
	m.mu.Lock()
	m.cfg = cfg
	seedingEnabled := cfg.EnableSeeding && !cfg.DisableUpload
	m.mu.Unlock()

	if m.torrentEngine != nil {
		m.torrentEngine.ApplyConfig(cfg)
	}

	// Update DB status for tasks that were seeding if seeding/uploading was disabled
	items, err := m.repo.ListDownloads()
	if err != nil {
		return
	}
	for _, item := range items {
		if item.Type != db.TypeTorrent {
			continue
		}
		if item.Status == db.StatusSeeding && !seedingEnabled {
			_ = m.repo.UpdateStatus(item.ID, db.StatusCompleted, "")
		} else if item.Status == db.StatusCompleted && seedingEnabled {
			m.mu.RLock()
			_, active := m.torrentTasks[item.ID]
			m.mu.RUnlock()
			if active {
				_ = m.repo.UpdateStatus(item.ID, db.StatusSeeding, "")
			}
		}
	}
}

// RegisterBroadcaster adds a callback for realtime WebSocket broadcasts
func (m *Manager) RegisterBroadcaster(fn BroadcastFunc) {
	m.bMu.Lock()
	defer m.bMu.Unlock()
	m.broadcasters = append(m.broadcasters, fn)
}

func (m *Manager) broadcast(event string, payload any) {
	m.bMu.RLock()
	defer m.bMu.RUnlock()
	for _, fn := range m.broadcasters {
		fn(event, payload)
	}
}

// Start begins the manager background loops (periodic ticker to persist and broadcast progress)
func (m *Manager) Start() {
	// Restore downloads from previous session:
	// - previously "downloading" items become "paused"
	// - previously "seeding" torrents resume seeding automatically if seeding is enabled
	items, err := m.repo.ListDownloads()
	if err == nil {
		for _, item := range items {
			if item.Status == db.StatusDownloading {
				_ = m.repo.UpdateStatus(item.ID, db.StatusPaused, "")
			} else if item.Status == db.StatusSeeding && item.Type == db.TypeTorrent {
				if m.shouldSeed() {
					m.restoreSeedingTask(item)
				} else {
					_ = m.repo.UpdateStatus(item.ID, db.StatusCompleted, "")
				}
			}
		}
	}

	go m.tickerLoop()
}

func (m *Manager) restoreSeedingTask(item *db.DownloadItem) {
	if _, err := os.Stat(item.SavePath); err != nil {
		_ = m.repo.UpdateStatus(item.ID, db.StatusCompleted, "")
		return
	}
	saveDir := filepath.Dir(item.SavePath)

	if torrentBytes, err := os.ReadFile(m.torrentFilePath(item.ID)); err == nil && len(torrentBytes) > 0 {
		task, addErr := m.torrentEngine.AddSeedTorrent(
			item.ID,
			torrentBytes,
			saveDir,
			nil,
			nil,
			nil,
			func(err error) {
				_ = m.repo.UpdateStatus(item.ID, db.StatusError, err.Error())
			},
		)
		if addErr == nil {
			m.mu.Lock()
			m.torrentTasks[item.ID] = task
			m.mu.Unlock()
			return
		}
	}

	if strings.HasPrefix(strings.ToLower(item.Source), "magnet:") {
		task, addErr := m.torrentEngine.AddMagnet(
			item.ID,
			item.Source,
			saveDir,
			nil,
			nil,
			nil,
			func(err error) {
				_ = m.repo.UpdateStatus(item.ID, db.StatusError, err.Error())
			},
		)
		if addErr == nil {
			m.mu.Lock()
			m.torrentTasks[item.ID] = task
			m.mu.Unlock()
			return
		}
	}

	_ = m.repo.UpdateStatus(item.ID, db.StatusCompleted, "")
}

// Stop gracefully stops the manager and engines
func (m *Manager) Stop() {
	m.cancel()
	if m.torrentEngine != nil {
		m.torrentEngine.Close()
	}
}

func (m *Manager) tickerLoop() {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			snapshots := m.ListSnapshots()
			stats := m.CalculateStats(snapshots)

			// Broadcast realtime snapshot & global stats over WebSocket
			m.broadcast("progress", snapshots)
			m.broadcast("stats", stats)

			// Update persistent DB values for actively downloading items
			for _, s := range snapshots {
				if s.Status == db.StatusDownloading {
					_ = m.repo.UpdateProgress(s.ID, s.DownloadedBytes, s.TotalBytes, s.Status)
				}
			}
		}
	}
}

// AddHTTP initiates an HTTP or HTTPS download
func (m *Manager) AddHTTP(url string, customName string, saveDir string) (*Snapshot, error) {
	if url == "" {
		return nil, errors.New("url cannot be empty")
	}

	if saveDir == "" {
		saveDir = m.cfg.DownloadDir
	}
	_ = os.MkdirAll(saveDir, 0755)

	name := customName
	if name == "" {
		name = extractNameFromURL(url)
	}

	id := uuid.New().String()
	targetPath := filepath.Join(saveDir, name)

	item := &db.DownloadItem{
		ID:              id,
		Name:            name,
		Type:            db.TypeHTTP,
		Source:          url,
		SavePath:        targetPath,
		TotalBytes:      0,
		DownloadedBytes: 0,
		Status:          db.StatusDownloading,
	}

	if err := m.repo.CreateDownload(item); err != nil {
		return nil, fmt.Errorf("failed to save download to database: %w", err)
	}

	task := downHttp.NewTask(downHttp.TaskOptions{
		ID:         id,
		URL:        url,
		SaveDir:    saveDir,
		CustomName: customName,
		OnProgress: func(downloaded, total, speed int64) {
			// Instant progress callback if needed
		},
		OnComplete: func(finalPath string, totalBytes int64) {
			_ = m.repo.UpdateDetails(id, filepath.Base(finalPath), finalPath, totalBytes, "")
			_ = m.repo.UpdateProgress(id, totalBytes, totalBytes, db.StatusCompleted)
			_ = m.repo.UpdateStatus(id, db.StatusCompleted, "")
			m.mu.Lock()
			delete(m.httpTasks, id)
			m.mu.Unlock()
			m.broadcast("completed", id)
		},
		OnError: func(err error) {
			_ = m.repo.UpdateStatus(id, db.StatusError, err.Error())
			m.mu.Lock()
			delete(m.httpTasks, id)
			m.mu.Unlock()
			m.broadcast("error", map[string]string{"id": id, "error": err.Error()})
		},
	})

	m.mu.Lock()
	m.httpTasks[id] = task
	m.mu.Unlock()

	if err := task.Start(m.ctx); err != nil {
		_ = m.repo.UpdateStatus(id, db.StatusError, err.Error())
		return nil, err
	}

	m.broadcast("added", id)
	return m.GetSnapshot(id)
}

func (m *Manager) handleTorrentComplete(id string, totalBytes int64) {
	finalStatus := db.StatusCompleted
	eventName := "completed"
	if m.shouldSeed() {
		finalStatus = db.StatusSeeding
		eventName = "seeding"
	}

	_ = m.repo.UpdateProgress(id, totalBytes, totalBytes, finalStatus)
	_ = m.repo.UpdateStatus(id, finalStatus, "")
	m.broadcast(eventName, id)
}

// AddMagnet initiates a Torrent download via magnet URI
func (m *Manager) AddMagnet(magnetURI string, saveDir string) (*Snapshot, error) {
	if magnetURI == "" {
		return nil, errors.New("magnet URI cannot be empty")
	}
	if err := downTorrent.ValidateMagnet(magnetURI); err != nil {
		return nil, err
	}

	if saveDir == "" {
		saveDir = m.cfg.DownloadDir
	}
	_ = os.MkdirAll(saveDir, 0755)

	id := uuid.New().String()
	name := "Retrieving torrent metadata..."

	item := &db.DownloadItem{
		ID:              id,
		Name:            name,
		Type:            db.TypeTorrent,
		Source:          magnetURI,
		SavePath:        filepath.Join(saveDir, id),
		TotalBytes:      0,
		DownloadedBytes: 0,
		Status:          db.StatusDownloading,
	}

	if err := m.repo.CreateDownload(item); err != nil {
		return nil, fmt.Errorf("failed to save torrent to database: %w", err)
	}

	task, err := m.torrentEngine.AddMagnet(
		id,
		magnetURI,
		saveDir,
		func(tName string, totalBytes int64, files []downTorrent.FileInfo) {
			meta := downTorrent.SerializeFiles(files)
			finalPath := filepath.Join(saveDir, tName)
			_ = m.repo.UpdateDetails(id, tName, finalPath, totalBytes, meta)
			// Persist resolved metainfo as .torrent so user can export/share or resume cleanly
			if rawBytes, _, expErr := m.torrentEngine.ExportMetainfo(id); expErr == nil {
				m.saveTorrentFileBytes(id, rawBytes)
			}
			m.broadcast("metadata_resolved", id)
		},
		func(downloaded, total, dSpeed, uSpeed int64, peers int) {
			// Real-time progress updates handled by ticker
		},
		func(totalBytes int64) {
			m.handleTorrentComplete(id, totalBytes)
		},
		func(err error) {
			_ = m.repo.UpdateStatus(id, db.StatusError, err.Error())
			m.broadcast("error", map[string]string{"id": id, "error": err.Error()})
		},
	)
	if err != nil {
		_ = m.repo.DeleteDownload(id)
		return nil, err
	}

	m.mu.Lock()
	m.torrentTasks[id] = task
	m.mu.Unlock()

	m.broadcast("added", id)
	return m.GetSnapshot(id)
}

// AddTorrentFile initiates a Torrent download from .torrent file contents
func (m *Manager) AddTorrentFile(fileBytes []byte, filename string, saveDir string) (*Snapshot, error) {
	if len(fileBytes) == 0 {
		return nil, errors.New("torrent file data is empty")
	}
	if err := downTorrent.ValidateTorrentFile(fileBytes); err != nil {
		return nil, err
	}

	if saveDir == "" {
		saveDir = m.cfg.DownloadDir
	}
	_ = os.MkdirAll(saveDir, 0755)

	id := uuid.New().String()
	name := strings.TrimSuffix(filename, ".torrent")
	if name == "" {
		name = "Torrent Download"
	}

	item := &db.DownloadItem{
		ID:              id,
		Name:            name,
		Type:            db.TypeTorrent,
		Source:          filename,
		SavePath:        filepath.Join(saveDir, name),
		TotalBytes:      0,
		DownloadedBytes: 0,
		Status:          db.StatusDownloading,
	}

	if err := m.repo.CreateDownload(item); err != nil {
		return nil, fmt.Errorf("failed to save torrent to database: %w", err)
	}

	m.saveTorrentFileBytes(id, fileBytes)

	task, err := m.torrentEngine.AddTorrentFile(
		id,
		fileBytes,
		saveDir,
		func(tName string, totalBytes int64, files []downTorrent.FileInfo) {
			meta := downTorrent.SerializeFiles(files)
			finalPath := filepath.Join(saveDir, tName)
			_ = m.repo.UpdateDetails(id, tName, finalPath, totalBytes, meta)
			m.broadcast("metadata_resolved", id)
		},
		func(downloaded, total, dSpeed, uSpeed int64, peers int) {},
		func(totalBytes int64) {
			m.handleTorrentComplete(id, totalBytes)
		},
		func(err error) {
			_ = m.repo.UpdateStatus(id, db.StatusError, err.Error())
			m.broadcast("error", map[string]string{"id": id, "error": err.Error()})
		},
	)
	if err != nil {
		_ = os.Remove(m.torrentFilePath(id))
		_ = m.repo.DeleteDownload(id)
		return nil, err
	}

	m.mu.Lock()
	m.torrentTasks[id] = task
	m.mu.Unlock()

	m.broadcast("added", id)
	return m.GetSnapshot(id)
}

// CreateAndShareTorrent creates a .torrent and magnet URI from a local file/folder and begins seeding it
func (m *Manager) CreateAndShareTorrent(targetPath string, trackers []string, comment string, private bool) (*ShareTorrentResult, error) {
	created, err := downTorrent.CreateTorrent(targetPath, trackers, comment, private)
	if err != nil {
		return nil, err
	}

	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return nil, err
	}
	parentDir := filepath.Dir(absTarget)

	id := uuid.New().String()
	initialStatus := db.StatusSeeding
	if !m.shouldSeed() {
		initialStatus = db.StatusPaused
	}

	item := &db.DownloadItem{
		ID:              id,
		Name:            created.Name,
		Type:            db.TypeTorrent,
		Source:          created.MagnetURI,
		SavePath:        absTarget,
		TotalBytes:      created.TotalBytes,
		DownloadedBytes: created.TotalBytes,
		Status:          initialStatus,
		Metadata:        downTorrent.SerializeFiles(created.Files),
	}

	if err := m.repo.CreateDownload(item); err != nil {
		return nil, fmt.Errorf("failed to store shared torrent: %w", err)
	}
	_ = m.repo.UpdateStatus(id, initialStatus, "")

	m.saveTorrentFileBytes(id, created.Bytes)

	task, err := m.torrentEngine.AddSeedTorrent(
		id,
		created.Bytes,
		parentDir,
		nil,
		nil,
		nil,
		func(err error) {
			_ = m.repo.UpdateStatus(id, db.StatusError, err.Error())
			m.broadcast("error", map[string]string{"id": id, "error": err.Error()})
		},
	)
	if err != nil {
		_ = os.Remove(m.torrentFilePath(id))
		_ = m.repo.DeleteDownload(id)
		return nil, err
	}

	if initialStatus == db.StatusPaused {
		task.Pause()
	}

	m.mu.Lock()
	m.torrentTasks[id] = task
	m.mu.Unlock()

	m.broadcast("added", id)
	snap, err := m.GetSnapshot(id)
	if err != nil {
		return nil, err
	}

	return &ShareTorrentResult{
		Download:           snap,
		MagnetURI:          created.MagnetURI,
		InfoHash:           created.InfoHash,
		TorrentDownloadURL: fmt.Sprintf("/api/downloads/%s/torrent", id),
	}, nil
}

// GetTorrentFile returns the .torrent metainfo bytes and filename for sharing/downloading
func (m *Manager) GetTorrentFile(id string) ([]byte, string, error) {
	item, err := m.repo.GetDownload(id)
	if err != nil || item == nil {
		return nil, "", errors.New("download not found")
	}
	if item.Type != db.TypeTorrent {
		return nil, "", errors.New("download is not a torrent")
	}

	fileName := item.Name
	if fileName == "" {
		fileName = id
	}
	if !strings.HasSuffix(strings.ToLower(fileName), ".torrent") {
		fileName += ".torrent"
	}

	if data, err := os.ReadFile(m.torrentFilePath(id)); err == nil && len(data) > 0 {
		return data, fileName, nil
	}

	data, liveName, err := m.torrentEngine.ExportMetainfo(id)
	if err != nil {
		return nil, "", errors.New("torrent metadata file is not available yet")
	}
	m.saveTorrentFileBytes(id, data)
	if liveName != "" {
		fileName = liveName + ".torrent"
	}
	return data, fileName, nil
}

// Pause pauses an active download or seeding torrent
func (m *Manager) Pause(id string) error {
	m.mu.Lock()
	httpTask, hasHttp := m.httpTasks[id]
	torrentTask, hasTorrent := m.torrentTasks[id]
	m.mu.Unlock()

	if hasHttp && httpTask != nil {
		dl, total, _ := httpTask.GetStats()
		httpTask.Pause()
		if dl > 0 || total > 0 {
			_ = m.repo.UpdateProgress(id, dl, total, db.StatusPaused)
		}
		m.mu.Lock()
		delete(m.httpTasks, id)
		m.mu.Unlock()
	}

	if hasTorrent && torrentTask != nil {
		torrentTask.Pause()
	}

	err := m.repo.UpdateStatus(id, db.StatusPaused, "")
	m.broadcast("paused", id)
	return err
}

// Resume resumes a paused/completed download or starts seeding a completed torrent
func (m *Manager) Resume(id string) error {
	item, err := m.repo.GetDownload(id)
	if err != nil || item == nil {
		return fmt.Errorf("download not found: %s", id)
	}

	if item.Status == db.StatusDownloading || item.Status == db.StatusSeeding {
		return nil
	}

	if item.Type == db.TypeHTTP {
		task := downHttp.NewTask(downHttp.TaskOptions{
			ID:         id,
			URL:        item.Source,
			SaveDir:    filepath.Dir(item.SavePath),
			CustomName: filepath.Base(item.SavePath),
			OnComplete: func(finalPath string, totalBytes int64) {
				_ = m.repo.UpdateDetails(id, filepath.Base(finalPath), finalPath, totalBytes, "")
				_ = m.repo.UpdateProgress(id, totalBytes, totalBytes, db.StatusCompleted)
				_ = m.repo.UpdateStatus(id, db.StatusCompleted, "")
				m.mu.Lock()
				delete(m.httpTasks, id)
				m.mu.Unlock()
				m.broadcast("completed", id)
			},
			OnError: func(err error) {
				_ = m.repo.UpdateStatus(id, db.StatusError, err.Error())
				m.mu.Lock()
				delete(m.httpTasks, id)
				m.mu.Unlock()
				m.broadcast("error", map[string]string{"id": id, "error": err.Error()})
			},
		})

		m.mu.Lock()
		m.httpTasks[id] = task
		m.mu.Unlock()

		if err := task.Start(m.ctx); err != nil {
			_ = m.repo.UpdateStatus(id, db.StatusError, err.Error())
			return err
		}

		err = m.repo.UpdateStatus(id, db.StatusDownloading, "")
		m.broadcast("resumed", id)
		return err
	}

	if item.Type == db.TypeTorrent {
		alreadyCompleted := item.TotalBytes > 0 && item.DownloadedBytes >= item.TotalBytes
		targetStatus := db.StatusDownloading
		if alreadyCompleted {
			if !m.shouldSeed() {
				return errors.New("seeding is disabled in settings (enable seeding and turn off no-upload mode to seed)")
			}
			targetStatus = db.StatusSeeding
		}

		m.mu.RLock()
		torrentTask := m.torrentTasks[id]
		m.mu.RUnlock()

		if torrentTask != nil {
			torrentTask.Resume()
		} else {
			saveDir := filepath.Dir(item.SavePath)
			var newTask *downTorrent.Task

			if torrentBytes, readErr := os.ReadFile(m.torrentFilePath(id)); readErr == nil && len(torrentBytes) > 0 {
				if alreadyCompleted {
					newTask, err = m.torrentEngine.AddSeedTorrent(
						id,
						torrentBytes,
						saveDir,
						nil,
						nil,
						nil,
						func(err error) {
							_ = m.repo.UpdateStatus(id, db.StatusError, err.Error())
							m.broadcast("error", map[string]string{"id": id, "error": err.Error()})
						},
					)
				} else {
					newTask, err = m.torrentEngine.AddTorrentFile(
						id,
						torrentBytes,
						saveDir,
						func(tName string, totalBytes int64, files []downTorrent.FileInfo) {
							meta := downTorrent.SerializeFiles(files)
							_ = m.repo.UpdateDetails(id, tName, filepath.Join(saveDir, tName), totalBytes, meta)
						},
						func(downloaded, total, dSpeed, uSpeed int64, peers int) {},
						func(totalBytes int64) {
							m.handleTorrentComplete(id, totalBytes)
						},
						func(err error) {
							_ = m.repo.UpdateStatus(id, db.StatusError, err.Error())
							m.broadcast("error", map[string]string{"id": id, "error": err.Error()})
						},
					)
				}
			} else {
				newTask, err = m.torrentEngine.AddMagnet(
					id,
					item.Source,
					saveDir,
					func(tName string, totalBytes int64, files []downTorrent.FileInfo) {
						meta := downTorrent.SerializeFiles(files)
						_ = m.repo.UpdateDetails(id, tName, filepath.Join(saveDir, tName), totalBytes, meta)
					},
					func(downloaded, total, dSpeed, uSpeed int64, peers int) {},
					func(totalBytes int64) {
						m.handleTorrentComplete(id, totalBytes)
					},
					func(err error) {
						_ = m.repo.UpdateStatus(id, db.StatusError, err.Error())
						m.broadcast("error", map[string]string{"id": id, "error": err.Error()})
					},
				)
			}

			if err != nil {
				return err
			}
			m.mu.Lock()
			m.torrentTasks[id] = newTask
			m.mu.Unlock()
		}

		err = m.repo.UpdateStatus(id, targetStatus, "")
		m.broadcast("resumed", id)
		return err
	}

	return nil
}

// Delete removes a download and optionally deletes downloaded files
func (m *Manager) Delete(id string, deleteFiles bool) error {
	m.mu.Lock()
	httpTask, hasHttp := m.httpTasks[id]
	if hasHttp && httpTask != nil {
		httpTask.Pause()
		delete(m.httpTasks, id)
	}

	_, hasTorrent := m.torrentTasks[id]
	if hasTorrent {
		delete(m.torrentTasks, id)
	}
	m.mu.Unlock()

	if hasTorrent {
		m.torrentEngine.RemoveTask(id)
	}

	// Clean up saved .torrent metainfo file
	_ = os.Remove(m.torrentFilePath(id))

	item, _ := m.repo.GetDownload(id)

	if deleteFiles && item != nil && item.SavePath != "" {
		_ = os.Remove(item.SavePath)
		_ = os.Remove(item.SavePath + ".part")
		_ = os.RemoveAll(item.SavePath) // If directory (multi-file torrent)
	}

	err := m.repo.DeleteDownload(id)
	m.broadcast("deleted", id)
	return err
}

func (m *Manager) enrichTorrentSnapshot(snap *Snapshot, item *db.DownloadItem, torrentTask *downTorrent.Task) {
	if strings.HasPrefix(strings.ToLower(item.Source), "magnet:") {
		snap.MagnetURI = item.Source
	} else if m.torrentEngine != nil {
		if magnet := m.torrentEngine.GetMagnetURI(item.ID); magnet != "" {
			snap.MagnetURI = magnet
		}
	}
	snap.HasTorrentFile = m.hasSavedTorrentFile(item.ID)

	if torrentTask != nil {
		dl, total, ul, dSpeed, uSpeed, peers := torrentTask.GetStats()
		if dl > 0 || item.Status != db.StatusSeeding {
			snap.DownloadedBytes = dl
		}
		if total > 0 {
			snap.TotalBytes = total
		}
		snap.UploadedBytes = ul
		snap.DownloadSpeed = dSpeed
		snap.UploadSpeed = uSpeed
		snap.Peers = peers
		if snap.Status == db.StatusSeeding {
			snap.Progress = 100
			snap.ETA = -1
		} else {
			snap.Progress = CalculateProgress(snap.DownloadedBytes, snap.TotalBytes)
			snap.ETA = CalculateETA(snap.DownloadedBytes, snap.TotalBytes, dSpeed)
		}
	} else {
		snap.Progress = CalculateProgress(snap.DownloadedBytes, snap.TotalBytes)
	}
}

// GetSnapshot retrieves the snapshot for a given download
func (m *Manager) GetSnapshot(id string) (*Snapshot, error) {
	item, err := m.repo.GetDownload(id)
	if err != nil || item == nil {
		return nil, errors.New("download not found")
	}

	snap := &Snapshot{
		ID:              item.ID,
		Name:            item.Name,
		Type:            item.Type,
		Source:          item.Source,
		SavePath:        item.SavePath,
		TotalBytes:      item.TotalBytes,
		DownloadedBytes: item.DownloadedBytes,
		Status:          item.Status,
		ErrorMessage:    item.ErrorMessage,
		CreatedAt:       item.CreatedAt,
		UpdatedAt:       item.UpdatedAt,
		CompletedAt:     item.CompletedAt,
		ETA:             -1,
	}

	m.mu.RLock()
	httpTask := m.httpTasks[id]
	torrentTask := m.torrentTasks[id]
	m.mu.RUnlock()

	if httpTask != nil {
		dl, total, speed := httpTask.GetStats()
		snap.DownloadedBytes = dl
		if total > 0 {
			snap.TotalBytes = total
		}
		snap.DownloadSpeed = speed
		snap.Progress = CalculateProgress(snap.DownloadedBytes, snap.TotalBytes)
		snap.ETA = CalculateETA(snap.DownloadedBytes, snap.TotalBytes, speed)
	} else if item.Type == db.TypeTorrent {
		m.enrichTorrentSnapshot(snap, item, torrentTask)
	} else {
		snap.Progress = CalculateProgress(snap.DownloadedBytes, snap.TotalBytes)
	}

	return snap, nil
}

// ListSnapshots returns all downloads with real-time stats
func (m *Manager) ListSnapshots() []*Snapshot {
	items, err := m.repo.ListDownloads()
	if err != nil {
		return []*Snapshot{}
	}

	m.mu.RLock()
	httpMap := make(map[string]*downHttp.Task, len(m.httpTasks))
	for k, v := range m.httpTasks {
		httpMap[k] = v
	}
	torrentMap := make(map[string]*downTorrent.Task, len(m.torrentTasks))
	for k, v := range m.torrentTasks {
		torrentMap[k] = v
	}
	m.mu.RUnlock()

	list := make([]*Snapshot, 0, len(items))
	for _, item := range items {
		snap := &Snapshot{
			ID:              item.ID,
			Name:            item.Name,
			Type:            item.Type,
			Source:          item.Source,
			SavePath:        item.SavePath,
			TotalBytes:      item.TotalBytes,
			DownloadedBytes: item.DownloadedBytes,
			Status:          item.Status,
			ErrorMessage:    item.ErrorMessage,
			CreatedAt:       item.CreatedAt,
			UpdatedAt:       item.UpdatedAt,
			CompletedAt:     item.CompletedAt,
			ETA:             -1,
		}

		if httpTask := httpMap[item.ID]; httpTask != nil {
			dl, total, speed := httpTask.GetStats()
			snap.DownloadedBytes = dl
			if total > 0 {
				snap.TotalBytes = total
			}
			snap.DownloadSpeed = speed
			snap.Progress = CalculateProgress(snap.DownloadedBytes, snap.TotalBytes)
			snap.ETA = CalculateETA(snap.DownloadedBytes, snap.TotalBytes, speed)
		} else if item.Type == db.TypeTorrent {
			m.enrichTorrentSnapshot(snap, item, torrentMap[item.ID])
		} else {
			snap.Progress = CalculateProgress(snap.DownloadedBytes, snap.TotalBytes)
		}

		list = append(list, snap)
	}

	return list
}

// CalculateStats aggregates stats from snapshots
func (m *Manager) CalculateStats(snapshots []*Snapshot) *db.GlobalStats {
	stats := &db.GlobalStats{
		TotalDownloads: len(snapshots),
	}

	for _, s := range snapshots {
		switch s.Status {
		case db.StatusDownloading:
			stats.ActiveDownloads++
			stats.TotalDownloadSpeed += s.DownloadSpeed
			stats.TotalUploadSpeed += s.UploadSpeed
		case db.StatusSeeding:
			stats.SeedingDownloads++
			stats.TotalUploadSpeed += s.UploadSpeed
		case db.StatusCompleted:
			stats.CompletedDownloads++
		case db.StatusPaused:
			stats.PausedDownloads++
		case db.StatusError:
			stats.FailedDownloads++
		}
	}

	return stats
}

func extractNameFromURL(rawURL string) string {
	parts := strings.Split(rawURL, "/")
	if len(parts) > 0 {
		last := parts[len(parts)-1]
		if idx := strings.Index(last, "?"); idx != -1 {
			last = last[:idx]
		}
		if last != "" {
			return last
		}
	}
	return "download"
}
