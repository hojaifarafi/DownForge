package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// FolderEntry represents a subdirectory in the folder browser
type FolderEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// FileEntry represents a regular file in the file/folder browser
type FileEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// ListFoldersResponse is returned by GET /api/folders
type ListFoldersResponse struct {
	CurrentPath           string        `json:"current_path"`
	ParentPath            string        `json:"parent_path"`
	Folders               []FolderEntry `json:"folders"`
	Files                 []FileEntry   `json:"files,omitempty"`
	Shortcuts             []FolderEntry `json:"shortcuts"`
	NativePickerAvailable bool          `json:"native_picker_available"`
}

// ListFolders handles GET /api/folders?path=...&showHidden=false&includeFiles=false
func (h *Handler) ListFolders(w http.ResponseWriter, r *http.Request) {
	reqPath := strings.TrimSpace(r.URL.Query().Get("path"))
	showHidden := r.URL.Query().Get("showHidden") == "true"
	includeFiles := r.URL.Query().Get("includeFiles") == "true"

	if reqPath == "" {
		reqPath = h.getDefaultDownloadDir()
	}

	currentPath, err := resolveExistingDir(reqPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to resolve directory: "+err.Error())
		return
	}

	entries, err := os.ReadDir(currentPath)
	if err != nil {
		writeError(w, http.StatusForbidden, "cannot read directory: "+err.Error())
		return
	}

	folders := make([]FolderEntry, 0, len(entries))
	var files []FileEntry
	if includeFiles {
		files = make([]FileEntry, 0)
	}

	for _, entry := range entries {
		name := entry.Name()
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}

		fullPath := filepath.Join(currentPath, name)
		isDir := entry.IsDir()
		var fileInfo os.FileInfo
		if !isDir && entry.Type()&os.ModeSymlink != 0 {
			if info, statErr := os.Stat(fullPath); statErr == nil {
				fileInfo = info
				if info.IsDir() {
					isDir = true
				}
			}
		}

		if isDir {
			folders = append(folders, FolderEntry{
				Name: name,
				Path: fullPath,
			})
		} else if includeFiles {
			var size int64
			if fileInfo != nil {
				size = fileInfo.Size()
			} else if info, infoErr := entry.Info(); infoErr == nil {
				size = info.Size()
			}
			files = append(files, FileEntry{
				Name: name,
				Path: fullPath,
				Size: size,
			})
		}
	}

	sort.Slice(folders, func(i, j int) bool {
		return strings.ToLower(folders[i].Name) < strings.ToLower(folders[j].Name)
	})
	if len(files) > 1 {
		sort.Slice(files, func(i, j int) bool {
			return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name)
		})
	}

	parentPath := filepath.Dir(currentPath)
	if parentPath == currentPath {
		parentPath = ""
	}

	writeJSON(w, http.StatusOK, ListFoldersResponse{
		CurrentPath:           currentPath,
		ParentPath:            parentPath,
		Folders:               folders,
		Files:                 files,
		Shortcuts:             h.buildFolderShortcuts(),
		NativePickerAvailable: isNativePickerAvailable(),
	})
}

// CreateFolder handles POST /api/folders
func (h *Handler) CreateFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ParentPath string `json:"parent_path"`
		Name       string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		writeError(w, http.StatusBadRequest, "invalid folder name")
		return
	}

	parentPath := strings.TrimSpace(req.ParentPath)
	if parentPath == "" {
		parentPath = h.getDefaultDownloadDir()
	}

	resolvedParent, err := resolveExistingDir(parentPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, "parent directory not accessible")
		return
	}

	newPath := filepath.Join(resolvedParent, name)
	if err := os.MkdirAll(newPath, 0755); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create folder: "+err.Error())
		return
	}

	writeJSON(w, http.StatusCreated, FolderEntry{
		Name: name,
		Path: newPath,
	})
}

// SelectFolder handles POST /api/select-folder using the native OS folder dialog if available
func (h *Handler) SelectFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InitialPath string `json:"initial_path"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	initial := strings.TrimSpace(req.InitialPath)
	if initial == "" {
		initial = h.getDefaultDownloadDir()
	}
	if resolved, err := resolveExistingDir(initial); err == nil {
		initial = resolved
	}

	if !isNativePickerAvailable() {
		writeJSON(w, http.StatusNotImplemented, map[string]any{
			"supported": false,
			"error":     "native folder dialog is unavailable in this environment",
		})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
	defer cancel()

	selected, cancelled, err := openNativeFolderDialog(ctx, initial)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if cancelled {
		writeJSON(w, http.StatusOK, map[string]any{
			"supported": true,
			"cancelled": true,
			"path":      "",
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"supported": true,
		"cancelled": false,
		"path":      filepath.Clean(selected),
	})
}

func resolveExistingDir(rawPath string) (string, error) {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		if home, err := os.UserHomeDir(); err == nil {
			p = home
		} else {
			p = "."
		}
	}

	if strings.HasPrefix(p, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				p = home
			} else if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
				p = filepath.Join(home, p[2:])
			}
		}
	}

	absPath, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}

	// Walk up until we find an existing directory
	candidate := absPath
	for {
		info, statErr := os.Stat(candidate)
		if statErr == nil {
			if info.IsDir() {
				return candidate, nil
			}
			return filepath.Dir(candidate), nil
		}

		parent := filepath.Dir(candidate)
		if parent == candidate {
			break
		}
		candidate = parent
	}

	if home, err := os.UserHomeDir(); err == nil {
		return home, nil
	}
	return ".", errors.New("could not find an existing directory")
}

func (h *Handler) buildFolderShortcuts() []FolderEntry {
	seen := make(map[string]bool)
	shortcuts := make([]FolderEntry, 0, 8)

	addIfExists := func(label, dir string) {
		if dir == "" {
			return
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return
		}
		if seen[abs] {
			return
		}
		if info, err := os.Stat(abs); err == nil && info.IsDir() {
			seen[abs] = true
			shortcuts = append(shortcuts, FolderEntry{Name: label, Path: abs})
		}
	}

	addIfExists("Default", h.getDefaultDownloadDir())

	if home, err := os.UserHomeDir(); err == nil {
		addIfExists("Downloads", filepath.Join(home, "Downloads"))
		addIfExists("Home", home)
		addIfExists("Desktop", filepath.Join(home, "Desktop"))
		addIfExists("Documents", filepath.Join(home, "Documents"))
		addIfExists("Videos", filepath.Join(home, "Videos"))
	}

	if runtime.GOOS == "windows" {
		for _, drive := range "CDEFGHIJKLMNOPQRSTUVWXYZ" {
			root := string(drive) + `:\`
			addIfExists(string(drive)+":", root)
		}
	} else {
		addIfExists("Root", "/")
	}

	return shortcuts
}

func isNativePickerAvailable() bool {
	switch runtime.GOOS {
	case "darwin", "windows":
		return true
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return false
		}
		for _, bin := range []string{"zenity", "kdialog", "yad"} {
			if _, err := exec.LookPath(bin); err == nil {
				return true
			}
		}
		return false
	}
}

func openNativeFolderDialog(ctx context.Context, initialPath string) (string, bool, error) {
	var cmd *exec.Cmd

	switch runtime.GOOS {
	case "darwin":
		script := `POSIX path of (choose folder with prompt "Select Download Folder")`
		cmd = exec.CommandContext(ctx, "osascript", "-e", script)
	case "windows":
		psScript := `Add-Type -AssemblyName System.Windows.Forms; $f = New-Object System.Windows.Forms.FolderBrowserDialog; $f.Description = 'Select Download Folder'; if ($f.ShowDialog() -eq 'OK') { Write-Output $f.SelectedPath }`
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-Command", psScript)
	default:
		if _, err := exec.LookPath("zenity"); err == nil {
			args := []string{"--file-selection", "--directory", "--title=Select Download Folder"}
			if initialPath != "" {
				args = append(args, "--filename="+strings.TrimRight(initialPath, "/")+"/")
			}
			cmd = exec.CommandContext(ctx, "zenity", args...)
		} else if _, err := exec.LookPath("kdialog"); err == nil {
			cmd = exec.CommandContext(ctx, "kdialog", "--getexistingdirectory", initialPath, "--title", "Select Download Folder")
		} else if _, err := exec.LookPath("yad"); err == nil {
			args := []string{"--file", "--directory", "--title=Select Download Folder"}
			if initialPath != "" {
				args = append(args, "--filename="+strings.TrimRight(initialPath, "/")+"/")
			}
			cmd = exec.CommandContext(ctx, "yad", args...)
		} else {
			return "", false, errors.New("no native folder picker tool found")
		}
	}

	out, err := cmd.Output()
	selected := strings.TrimSpace(string(out))

	if err != nil {
		if ctx.Err() != nil {
			return "", true, nil
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && selected == "" {
			// Non-zero exit with empty output typically means the user clicked Cancel
			return "", true, nil
		}
		return "", false, err
	}

	if selected == "" {
		return "", true, nil
	}

	return selected, false, nil
}
