package torrent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"

	"downforge/internal/config"
)

// DefaultPublicTrackers are reliable open trackers included when creating public torrents
var DefaultPublicTrackers = []string{
	"udp://tracker.opentrackr.org:1337/announce",
	"udp://open.tracker.cl:1337/announce",
	"udp://tracker.openbittorrent.com:6969/announce",
	"udp://exodus.desync.com:6969/announce",
}

// Engine manages the shared torrent client
type Engine struct {
	client          *torrent.Client
	cfg             *config.Config
	uploadLimiter   *rate.Limiter
	downloadLimiter *rate.Limiter
	mu              sync.RWMutex
	tasks           map[string]*Task
}

// FileInfo provides info about an individual file in a multi-file torrent
type FileInfo struct {
	Path   string `json:"path"`
	Length int64  `json:"length"`
}

// CreatedTorrent holds the generated .torrent file and metadata for sharing
type CreatedTorrent struct {
	Bytes      []byte
	MagnetURI  string
	InfoHash   string
	Name       string
	TotalBytes int64
	Files      []FileInfo
}

// Task represents an active or seeding torrent task
type Task struct {
	ID              string
	Source          string // Magnet or torrent file path
	SaveDir         string
	Torrent         *torrent.Torrent
	customStorage   storage.ClientImplCloser
	Name            string
	TotalBytes      atomic.Int64
	DownloadedBytes atomic.Int64
	UploadedBytes   atomic.Int64
	DownloadSpeed   atomic.Int64
	UploadSpeed     atomic.Int64
	Peers           atomic.Int32
	isPaused        atomic.Bool
	isDone          atomic.Bool
	engine          *Engine
	cancel          context.CancelFunc
	mu              sync.RWMutex
	onInfoGot       func(name string, totalBytes int64, files []FileInfo)
	onProgress      func(downloaded, total, dSpeed, uSpeed int64, peers int)
	onComplete      func(totalBytes int64)
	onError         func(err error)
}

func makeRateLimiter(kbPerSec int) *rate.Limiter {
	if kbPerSec <= 0 {
		return rate.NewLimiter(rate.Inf, 64*1024)
	}
	bytesPerSec := kbPerSec * 1024
	burst := bytesPerSec
	if burst < 64*1024 {
		burst = 64 * 1024
	}
	return rate.NewLimiter(rate.Limit(bytesPerSec), burst)
}

func updateRateLimiter(limiter *rate.Limiter, kbPerSec int) {
	if limiter == nil {
		return
	}
	if kbPerSec <= 0 {
		limiter.SetLimit(rate.Inf)
		limiter.SetBurst(64 * 1024)
		return
	}
	bytesPerSec := kbPerSec * 1024
	burst := bytesPerSec
	if burst < 64*1024 {
		burst = 64 * 1024
	}
	limiter.SetLimit(rate.Limit(bytesPerSec))
	limiter.SetBurst(burst)
}

// NewEngine creates and configures the torrent engine
func NewEngine(cfg *config.Config) (*Engine, error) {
	uploadLimiter := makeRateLimiter(cfg.UploadRateLimit)
	downloadLimiter := makeRateLimiter(cfg.DownloadRateLimit)

	clientConfig := torrent.NewDefaultClientConfig()
	clientConfig.DataDir = cfg.DownloadDir
	clientConfig.NoDHT = !cfg.EnableDHT
	clientConfig.DisablePEX = !cfg.EnablePEX
	// Enable seeding capability on the client; per-torrent upload permission
	// is enforced dynamically via AllowDataUpload / DisallowDataUpload so
	// EnableSeeding & DisableUpload settings take effect immediately without restart.
	clientConfig.Seed = true
	clientConfig.NoUpload = false
	clientConfig.UploadRateLimiter = uploadLimiter
	clientConfig.DownloadRateLimiter = downloadLimiter
	if cfg.TorrentPort > 0 {
		clientConfig.ListenPort = cfg.TorrentPort
	}

	cl, err := torrent.NewClient(clientConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create torrent client: %w", err)
	}

	return &Engine{
		client:          cl,
		cfg:             cfg,
		uploadLimiter:   uploadLimiter,
		downloadLimiter: downloadLimiter,
		tasks:           make(map[string]*Task),
	}, nil
}

// ApplyConfig dynamically applies updated rate limits and upload/seeding rules to all active tasks
func (e *Engine) ApplyConfig(cfg *config.Config) {
	e.mu.Lock()
	e.cfg = cfg
	updateRateLimiter(e.uploadLimiter, cfg.UploadRateLimit)
	updateRateLimiter(e.downloadLimiter, cfg.DownloadRateLimit)
	tasks := make([]*Task, 0, len(e.tasks))
	for _, task := range e.tasks {
		tasks = append(tasks, task)
	}
	e.mu.Unlock()

	for _, task := range tasks {
		task.syncUploadPolicy()
	}
}

func (e *Engine) uploadAllowed(isCompleted bool) bool {
	e.mu.RLock()
	disableUpload := e.cfg.DisableUpload
	enableSeeding := e.cfg.EnableSeeding
	e.mu.RUnlock()

	if disableUpload {
		return false
	}
	if isCompleted && !enableSeeding {
		return false
	}
	return true
}

// Close gracefully closes the engine
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, task := range e.tasks {
		task.stop()
	}
	if e.client != nil {
		e.client.Close()
	}
	for _, task := range e.tasks {
		if task.customStorage != nil {
			_ = task.customStorage.Close()
		}
	}
}

// ValidateMagnet checks that a magnet URI is well-formed and has an infohash
func ValidateMagnet(magnetURI string) error {
	spec, err := torrent.TorrentSpecFromMagnetUri(magnetURI)
	if err != nil {
		return fmt.Errorf("invalid magnet URI: %w", err)
	}
	if spec.InfoHash.IsZero() && !spec.InfoHashV2.Ok {
		return fmt.Errorf("invalid magnet URI: missing infohash (xt=urn:btih:...)")
	}
	return nil
}

// ValidateTorrentFile checks that raw bytes parse as a valid .torrent metainfo file
func ValidateTorrentFile(fileBytes []byte) error {
	mi, err := metainfo.Load(bytes.NewReader(fileBytes))
	if err != nil {
		return fmt.Errorf("invalid torrent file: %w", err)
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err != nil {
		return fmt.Errorf("invalid torrent metainfo: %w", err)
	}
	if spec.InfoHash.IsZero() && !spec.InfoHashV2.Ok {
		return fmt.Errorf("invalid torrent file: missing infohash")
	}
	return nil
}

func calculatePathSize(targetPath string) (int64, error) {
	info, err := os.Stat(targetPath)
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return info.Size(), nil
	}
	var total int64
	err = filepath.WalkDir(targetPath, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			fi, statErr := d.Info()
			if statErr != nil {
				return statErr
			}
			total += fi.Size()
		}
		return nil
	})
	return total, err
}

func choosePieceLength(totalBytes int64) int64 {
	switch {
	case totalBytes <= 16<<20: // <= 16 MiB
		return 256 << 10 // 256 KiB
	case totalBytes <= 256<<20: // <= 256 MiB
		return 512 << 10 // 512 KiB
	case totalBytes <= 1<<30: // <= 1 GiB
		return 1 << 20 // 1 MiB
	case totalBytes <= 4<<30: // <= 4 GiB
		return 2 << 20 // 2 MiB
	default:
		return 4 << 20 // 4 MiB
	}
}

// CreateTorrent builds a .torrent file and magnet URI from a local file or folder
func CreateTorrent(targetPath string, trackers []string, comment string, private bool) (*CreatedTorrent, error) {
	absPath, err := filepath.Abs(strings.TrimSpace(targetPath))
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	totalSize, err := calculatePathSize(absPath)
	if err != nil {
		return nil, fmt.Errorf("cannot access path: %w", err)
	}
	if totalSize <= 0 {
		return nil, errors.New("selected file or folder is empty")
	}

	info := metainfo.Info{
		PieceLength: choosePieceLength(totalSize),
	}
	if private {
		p := true
		info.Private = &p
	}

	if err := info.BuildFromFilePath(absPath); err != nil {
		return nil, fmt.Errorf("failed to hash files for torrent: %w", err)
	}

	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		return nil, fmt.Errorf("failed to encode torrent info: %w", err)
	}

	// Clean tracker list
	cleanTrackers := make([]string, 0, len(trackers))
	for _, tr := range trackers {
		t := strings.TrimSpace(tr)
		if t != "" {
			cleanTrackers = append(cleanTrackers, t)
		}
	}
	if len(cleanTrackers) == 0 && !private {
		cleanTrackers = append(cleanTrackers, DefaultPublicTrackers...)
	}

	mi := metainfo.MetaInfo{
		InfoBytes:    infoBytes,
		CreationDate: time.Now().Unix(),
		CreatedBy:    "DownForge",
		Comment:      strings.TrimSpace(comment),
	}
	if len(cleanTrackers) > 0 {
		mi.Announce = cleanTrackers[0]
		mi.AnnounceList = make(metainfo.AnnounceList, 0, len(cleanTrackers))
		for _, tr := range cleanTrackers {
			mi.AnnounceList = append(mi.AnnounceList, []string{tr})
		}
	}

	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		return nil, fmt.Errorf("failed to serialize torrent metainfo: %w", err)
	}

	magnet, err := mi.MagnetV2()
	if err != nil {
		return nil, fmt.Errorf("failed to generate magnet URI: %w", err)
	}

	var files []FileInfo
	if len(info.Files) > 0 {
		for _, f := range info.Files {
			files = append(files, FileInfo{
				Path:   f.DisplayPath(&info),
				Length: f.Length,
			})
		}
	} else {
		files = append(files, FileInfo{
			Path:   info.Name,
			Length: info.Length,
		})
	}

	return &CreatedTorrent{
		Bytes:      buf.Bytes(),
		MagnetURI:  magnet.String(),
		InfoHash:   mi.HashInfoBytes().HexString(),
		Name:       info.Name,
		TotalBytes: info.TotalLength(),
		Files:      files,
	}, nil
}

// AddMagnet creates and starts a torrent from a magnet URI
func (e *Engine) AddMagnet(id string, magnetURI string, saveDir string,
	onInfoGot func(name string, totalBytes int64, files []FileInfo),
	onProgress func(downloaded, total, dSpeed, uSpeed int64, peers int),
	onComplete func(totalBytes int64),
	onError func(err error),
) (*Task, error) {
	spec, err := torrent.TorrentSpecFromMagnetUri(magnetURI)
	if err != nil {
		return nil, fmt.Errorf("invalid magnet URI: %w", err)
	}
	if spec.InfoHash.IsZero() && !spec.InfoHashV2.Ok {
		return nil, fmt.Errorf("invalid magnet URI: missing infohash (xt=urn:btih:...)")
	}

	return e.addSpec(id, magnetURI, saveDir, spec, false, onInfoGot, onProgress, onComplete, onError)
}

// AddTorrentFile creates and starts a torrent from .torrent file bytes
func (e *Engine) AddTorrentFile(id string, fileBytes []byte, saveDir string,
	onInfoGot func(name string, totalBytes int64, files []FileInfo),
	onProgress func(downloaded, total, dSpeed, uSpeed int64, peers int),
	onComplete func(totalBytes int64),
	onError func(err error),
) (*Task, error) {
	mi, err := metainfo.Load(bytes.NewReader(fileBytes))
	if err != nil {
		return nil, fmt.Errorf("invalid torrent file: %w", err)
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err != nil {
		return nil, fmt.Errorf("invalid torrent metainfo: %w", err)
	}
	if spec.InfoHash.IsZero() && !spec.InfoHashV2.Ok {
		return nil, fmt.Errorf("invalid torrent file: missing infohash")
	}

	return e.addSpec(id, "torrent_file", saveDir, spec, false, onInfoGot, onProgress, onComplete, onError)
}

// AddSeedTorrent loads an existing local file/folder into the engine for immediate seeding
func (e *Engine) AddSeedTorrent(id string, fileBytes []byte, parentDir string,
	onInfoGot func(name string, totalBytes int64, files []FileInfo),
	onProgress func(downloaded, total, dSpeed, uSpeed int64, peers int),
	onComplete func(totalBytes int64),
	onError func(err error),
) (*Task, error) {
	mi, err := metainfo.Load(bytes.NewReader(fileBytes))
	if err != nil {
		return nil, fmt.Errorf("invalid torrent file: %w", err)
	}
	spec, err := torrent.TorrentSpecFromMetaInfoErr(mi)
	if err != nil {
		return nil, fmt.Errorf("invalid torrent metainfo: %w", err)
	}

	return e.addSpec(id, "shared_torrent", parentDir, spec, true, onInfoGot, onProgress, onComplete, onError)
}

func (e *Engine) addSpec(
	id string,
	source string,
	saveDir string,
	spec *torrent.TorrentSpec,
	alreadyComplete bool,
	onInfoGot func(name string, totalBytes int64, files []FileInfo),
	onProgress func(downloaded, total, dSpeed, uSpeed int64, peers int),
	onComplete func(totalBytes int64),
	onError func(err error),
) (*Task, error) {
	var customStorage storage.ClientImplCloser
	e.mu.RLock()
	defaultDir := e.cfg.DownloadDir
	e.mu.RUnlock()

	if saveDir != "" && filepath.Clean(saveDir) != filepath.Clean(defaultDir) {
		customStorage = storage.NewFile(saveDir)
		spec.Storage = customStorage
	}

	e.mu.Lock()
	t, _, err := e.client.AddTorrentSpec(spec)
	if err != nil {
		e.mu.Unlock()
		if customStorage != nil {
			_ = customStorage.Close()
		}
		return nil, fmt.Errorf("failed to add torrent: %w", err)
	}

	task := &Task{
		ID:            id,
		Source:        source,
		SaveDir:       saveDir,
		Torrent:       t,
		customStorage: customStorage,
		engine:        e,
		onInfoGot:     onInfoGot,
		onProgress:    onProgress,
		onComplete:    onComplete,
		onError:       onError,
	}
	if alreadyComplete {
		task.isDone.Store(true)
	}

	e.tasks[id] = task
	e.mu.Unlock()

	task.syncUploadPolicy()
	task.start(alreadyComplete)
	return task, nil
}

// GetTask returns a task by ID
func (e *Engine) GetTask(id string) *Task {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.tasks[id]
}

// ExportMetainfo returns serialized .torrent bytes for an active/seeding task if its metadata is known
func (e *Engine) ExportMetainfo(id string) ([]byte, string, error) {
	task := e.GetTask(id)
	if task == nil || task.Torrent == nil {
		return nil, "", errors.New("torrent task not active")
	}
	select {
	case <-task.Torrent.GotInfo():
	default:
		return nil, "", errors.New("torrent metadata not yet resolved")
	}

	mi := task.Torrent.Metainfo()
	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), task.Torrent.Name(), nil
}

// GetMagnetURI returns a magnet URI for a live task once info is resolved
func (e *Engine) GetMagnetURI(id string) string {
	task := e.GetTask(id)
	if task == nil || task.Torrent == nil {
		return ""
	}
	select {
	case <-task.Torrent.GotInfo():
	default:
		return ""
	}
	mi := task.Torrent.Metainfo()
	if m, err := mi.MagnetV2(); err == nil {
		return m.String()
	}
	return ""
}

// RemoveTask drops a torrent from the engine
func (e *Engine) RemoveTask(id string) {
	e.mu.Lock()
	task, ok := e.tasks[id]
	if ok {
		delete(e.tasks, id)
	}
	e.mu.Unlock()

	if ok && task != nil {
		task.stop()
		if task.Torrent != nil {
			task.Torrent.Drop()
		}
		if task.customStorage != nil {
			_ = task.customStorage.Close()
		}
	}
}

func (t *Task) start(alreadyComplete bool) {
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel

	go t.monitor(ctx, alreadyComplete)
}

func (t *Task) stop() {
	if t.cancel != nil {
		t.cancel()
	}
}

func (t *Task) syncUploadPolicy() {
	if t.Torrent == nil || t.engine == nil {
		return
	}
	if t.isPaused.Load() {
		t.Torrent.DisallowDataUpload()
		return
	}
	if t.engine.uploadAllowed(t.isDone.Load()) {
		t.Torrent.AllowDataUpload()
	} else {
		t.Torrent.DisallowDataUpload()
	}
}

// Pause pauses the torrent downloading and uploading
func (t *Task) Pause() {
	t.isPaused.Store(true)
	if t.Torrent != nil {
		t.Torrent.DisallowDataDownload()
		t.Torrent.DisallowDataUpload()
	}
	t.DownloadSpeed.Store(0)
	t.UploadSpeed.Store(0)
}

// Resume resumes the torrent downloading and/or seeding
func (t *Task) Resume() {
	t.isPaused.Store(false)
	if t.Torrent != nil {
		if !t.isDone.Load() {
			t.Torrent.AllowDataDownload()
			t.Torrent.DownloadAll()
		}
		t.syncUploadPolicy()
	}
}

// GetStats returns current progress snapshot
func (t *Task) GetStats() (downloaded, total, uploaded, dSpeed, uSpeed int64, peers int) {
	return t.DownloadedBytes.Load(),
		t.TotalBytes.Load(),
		t.UploadedBytes.Load(),
		t.DownloadSpeed.Load(),
		t.UploadSpeed.Load(),
		int(t.Peers.Load())
}

func (t *Task) monitor(ctx context.Context, alreadyComplete bool) {
	// Wait for metadata
	select {
	case <-ctx.Done():
		return
	case <-t.Torrent.GotInfo():
	}

	t.Name = t.Torrent.Name()
	totalBytes := t.Torrent.Length()
	t.TotalBytes.Store(totalBytes)

	var fileList []FileInfo
	for _, f := range t.Torrent.Files() {
		fileList = append(fileList, FileInfo{
			Path:   f.DisplayPath(),
			Length: f.Length(),
		})
	}

	if t.onInfoGot != nil {
		t.onInfoGot(t.Name, totalBytes, fileList)
	}

	if alreadyComplete {
		// Verify existing local pieces for seeding
		t.Torrent.VerifyData()
		t.DownloadedBytes.Store(totalBytes)
		t.syncUploadPolicy()
	} else if !t.isPaused.Load() {
		t.Torrent.DownloadAll()
		t.syncUploadPolicy()
	}

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	var lastBytes int64 = t.Torrent.BytesCompleted()
	initStats := t.Torrent.Stats()
	var lastUploadBytes int64 = initStats.BytesWrittenData.Int64()
	lastTime := time.Now()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			current := t.Torrent.BytesCompleted()
			if alreadyComplete && current == 0 {
				current = totalBytes
			}
			t.DownloadedBytes.Store(current)

			stats := t.Torrent.Stats()
			currentUpload := stats.BytesWrittenData.Int64()
			t.UploadedBytes.Store(currentUpload)
			t.Peers.Store(int32(len(t.Torrent.PeerConns())))

			elapsed := now.Sub(lastTime).Seconds()
			if elapsed > 0 {
				dSpeed := int64(float64(current-lastBytes) / elapsed)
				if dSpeed < 0 || t.isPaused.Load() {
					dSpeed = 0
				}
				t.DownloadSpeed.Store(dSpeed)

				uSpeed := int64(float64(currentUpload-lastUploadBytes) / elapsed)
				if uSpeed < 0 || t.isPaused.Load() {
					uSpeed = 0
				}
				t.UploadSpeed.Store(uSpeed)

				lastBytes = current
				lastUploadBytes = currentUpload
				lastTime = now

				if t.onProgress != nil {
					t.onProgress(current, t.TotalBytes.Load(), dSpeed, uSpeed, int(t.Peers.Load()))
				}
			}

			// Check completion
			total := t.TotalBytes.Load()
			if total > 0 && current >= total && !t.isDone.Load() {
				t.isDone.Store(true)
				t.syncUploadPolicy()
				if t.onComplete != nil {
					t.onComplete(total)
				}
			}
		}
	}
}

// SerializeFiles converts file list to JSON string for metadata storage
func SerializeFiles(files []FileInfo) string {
	data, err := json.Marshal(files)
	if err != nil {
		return "[]"
	}
	return string(data)
}

// TorrentSavePath determines where files are saved
func TorrentSavePath(baseDir, name string) string {
	return filepath.Join(baseDir, name)
}
