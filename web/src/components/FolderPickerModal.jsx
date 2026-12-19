import React, { useState, useEffect, useCallback, useMemo } from 'react';
import {
  X,
  Folder,
  FolderOpen,
  FolderPlus,
  ChevronRight,
  ArrowUp,
  Loader2,
  Check,
  Search,
  Eye,
  EyeOff,
  HardDrive,
  File,
} from 'lucide-react';
import { api, formatBytes } from '../services/api';

function splitBreadcrumbs(fullPath) {
  if (!fullPath) return [];
  const isWindows = /^[A-Za-z]:\\/.test(fullPath);
  if (isWindows) {
    const parts = fullPath.split('\\').filter(Boolean);
    const crumbs = [];
    parts.forEach((part, idx) => {
      const path = idx === 0 ? `${part}\\` : `${parts.slice(0, idx + 1).join('\\')}`;
      crumbs.push({ label: part, path });
    });
    return crumbs;
  }

  const parts = fullPath.split('/').filter(Boolean);
  const crumbs = [{ label: '/', path: '/' }];
  parts.forEach((part, idx) => {
    crumbs.push({
      label: part,
      path: '/' + parts.slice(0, idx + 1).join('/'),
    });
  });
  return crumbs;
}

export function FolderPickerModal({
  isOpen,
  initialPath,
  onSelect,
  onClose,
  allowFiles = false,
  title = 'Select Download Folder',
}) {
  const [currentPath, setCurrentPath] = useState(initialPath || '');
  const [parentPath, setParentPath] = useState('');
  const [folders, setFolders] = useState([]);
  const [files, setFiles] = useState([]);
  const [selectedFile, setSelectedFile] = useState(null);
  const [shortcuts, setShortcuts] = useState([]);
  const [nativePickerAvailable, setNativePickerAvailable] = useState(false);

  const [loading, setLoading] = useState(false);
  const [nativeLoading, setNativeLoading] = useState(false);
  const [error, setError] = useState('');
  const [search, setSearch] = useState('');
  const [showHidden, setShowHidden] = useState(false);

  const [creatingFolder, setCreatingFolder] = useState(false);
  const [newFolderName, setNewFolderName] = useState('');
  const [creatingLoading, setCreatingLoading] = useState(false);

  const loadDirectory = useCallback(
    async (targetPath, hiddenFlag) => {
      setLoading(true);
      setError('');
      setSelectedFile(null);
      try {
        const data = await api.listFolders(targetPath, hiddenFlag, allowFiles);
        setCurrentPath(data.current_path || '');
        setParentPath(data.parent_path || '');
        setFolders(Array.isArray(data.folders) ? data.folders : []);
        setFiles(Array.isArray(data.files) ? data.files : []);
        setShortcuts(Array.isArray(data.shortcuts) ? data.shortcuts : []);
        setNativePickerAvailable(Boolean(data.native_picker_available));
        setSearch('');
      } catch (err) {
        setError(err.message || 'Failed to load folder');
      } finally {
        setLoading(false);
      }
    },
    [allowFiles]
  );

  useEffect(() => {
    if (isOpen) {
      setCreatingFolder(false);
      setNewFolderName('');
      loadDirectory(initialPath || '', showHidden);
    }
  }, [isOpen, initialPath, showHidden, loadDirectory]);

  useEffect(() => {
    if (!isOpen) return;
    const handleKeyDown = (e) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [isOpen, onClose]);

  const filteredFolders = useMemo(() => {
    if (!search.trim()) return folders;
    const q = search.trim().toLowerCase();
    return folders.filter((f) => f.name.toLowerCase().includes(q));
  }, [folders, search]);

  const filteredFiles = useMemo(() => {
    if (!allowFiles) return [];
    if (!search.trim()) return files;
    const q = search.trim().toLowerCase();
    return files.filter((f) => f.name.toLowerCase().includes(q));
  }, [allowFiles, files, search]);

  const breadcrumbs = useMemo(() => splitBreadcrumbs(currentPath), [currentPath]);

  if (!isOpen) return null;

  const handleCreateFolder = async (e) => {
    e.preventDefault();
    const trimmed = newFolderName.trim();
    if (!trimmed) return;
    setCreatingLoading(true);
    setError('');
    try {
      const created = await api.createFolder(currentPath, trimmed);
      setCreatingFolder(false);
      setNewFolderName('');
      await loadDirectory(created.path, showHidden);
    } catch (err) {
      setError(err.message || 'Failed to create folder');
    } finally {
      setCreatingLoading(false);
    }
  };

  const handleNativeSelect = async () => {
    setNativeLoading(true);
    setError('');
    try {
      const res = await api.selectNativeFolder(currentPath);
      if (res && !res.cancelled && res.path) {
        onSelect(res.path);
        onClose();
      }
    } catch (err) {
      setError(err.message || 'Could not open system dialog');
    } finally {
      setNativeLoading(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-[60] flex items-center justify-center p-4 bg-black/75 backdrop-blur-sm animate-in fade-in duration-150"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="bg-slate-900 border border-slate-700/80 rounded-2xl w-full max-w-2xl overflow-hidden shadow-2xl flex flex-col max-h-[85vh]">
        {/* Header */}
        <div className="flex items-center justify-between px-5 py-4 border-b border-slate-800 shrink-0">
          <div className="flex items-center gap-2">
            <FolderOpen className="w-4 h-4 text-emerald-400" />
            <h3 className="text-sm font-semibold text-white">{title}</h3>
          </div>
          <div className="flex items-center gap-2">
            {nativePickerAvailable && !allowFiles && (
              <button
                type="button"
                onClick={handleNativeSelect}
                disabled={nativeLoading}
                title="Open OS Native Folder Dialog"
                className="flex items-center gap-1.5 px-2.5 py-1.5 text-[11px] font-medium text-slate-300 hover:text-white bg-slate-800 hover:bg-slate-700 border border-slate-700 rounded-lg transition-colors disabled:opacity-50"
              >
                {nativeLoading ? (
                  <Loader2 className="w-3.5 h-3.5 animate-spin" />
                ) : (
                  <HardDrive className="w-3.5 h-3.5 text-emerald-400" />
                )}
                <span>System Dialog</span>
              </button>
            )}
            <button
              type="button"
              onClick={onClose}
              className="text-slate-400 hover:text-slate-200 p-1 rounded-lg hover:bg-slate-800 transition-colors"
            >
              <X className="w-5 h-5" />
            </button>
          </div>
        </div>

        {/* Shortcuts */}
        {shortcuts.length > 0 && (
          <div className="px-5 py-2.5 border-b border-slate-800/80 bg-slate-950/40 flex items-center gap-1.5 overflow-x-auto shrink-0">
            {shortcuts.map((sc) => {
              const active = sc.path === currentPath;
              return (
                <button
                  key={sc.path}
                  type="button"
                  onClick={() => loadDirectory(sc.path, showHidden)}
                  title={sc.path}
                  className={`px-2.5 py-1 rounded-lg text-[11px] font-medium whitespace-nowrap transition-colors ${
                    active
                      ? 'bg-emerald-500/15 text-emerald-400 border border-emerald-500/30'
                      : 'bg-slate-900 text-slate-400 hover:text-slate-200 border border-slate-800 hover:border-slate-700'
                  }`}
                >
                  {sc.name}
                </button>
              );
            })}
          </div>
        )}

        {/* Toolbar & Breadcrumbs */}
        <div className="px-5 py-3 border-b border-slate-800/80 space-y-2.5 shrink-0">
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => parentPath && loadDirectory(parentPath, showHidden)}
              disabled={!parentPath || loading}
              title="Go up one folder"
              className="p-1.5 bg-slate-800 hover:bg-slate-700 text-slate-300 rounded-lg transition-colors disabled:opacity-40 disabled:cursor-not-allowed shrink-0"
            >
              <ArrowUp className="w-4 h-4" />
            </button>

            {/* Breadcrumb Path */}
            <div className="flex-1 flex items-center gap-0.5 overflow-x-auto bg-slate-950 border border-slate-800 rounded-lg px-2.5 py-1.5 text-xs font-mono">
              {breadcrumbs.map((crumb, idx) => (
                <React.Fragment key={crumb.path}>
                  {idx > 0 && (
                    <ChevronRight className="w-3 h-3 text-slate-600 shrink-0" />
                  )}
                  <button
                    type="button"
                    onClick={() => loadDirectory(crumb.path, showHidden)}
                    className={`px-1 py-0.5 rounded hover:bg-slate-800 whitespace-nowrap transition-colors ${
                      idx === breadcrumbs.length - 1
                        ? 'text-emerald-400 font-semibold'
                        : 'text-slate-400 hover:text-slate-200'
                    }`}
                  >
                    {crumb.label}
                  </button>
                </React.Fragment>
              ))}
            </div>

            <button
              type="button"
              onClick={() => setShowHidden((prev) => !prev)}
              title={showHidden ? 'Hide hidden folders' : 'Show hidden folders'}
              className={`p-1.5 rounded-lg border transition-colors shrink-0 ${
                showHidden
                  ? 'bg-emerald-500/10 text-emerald-400 border-emerald-500/30'
                  : 'bg-slate-800 text-slate-400 hover:text-slate-200 border-slate-700'
              }`}
            >
              {showHidden ? <Eye className="w-4 h-4" /> : <EyeOff className="w-4 h-4" />}
            </button>

            <button
              type="button"
              onClick={() => {
                setCreatingFolder((prev) => !prev);
                setNewFolderName('');
              }}
              title="Create new folder"
              className="flex items-center gap-1 px-2.5 py-1.5 bg-slate-800 hover:bg-slate-700 text-slate-200 rounded-lg text-xs font-medium transition-colors shrink-0"
            >
              <FolderPlus className="w-3.5 h-3.5 text-emerald-400" />
              <span className="hidden sm:inline">New Folder</span>
            </button>
          </div>

          {/* Inline Create New Folder Form */}
          {creatingFolder && (
            <form onSubmit={handleCreateFolder} className="flex items-center gap-2">
              <input
                type="text"
                autoFocus
                placeholder="New folder name..."
                value={newFolderName}
                onChange={(e) => setNewFolderName(e.target.value)}
                className="flex-1 bg-slate-950 border border-emerald-500/50 rounded-lg px-3 py-1.5 text-xs text-slate-100 placeholder-slate-500 focus:outline-none"
              />
              <button
                type="submit"
                disabled={creatingLoading || !newFolderName.trim()}
                className="px-3 py-1.5 bg-emerald-500 hover:bg-emerald-600 text-slate-950 font-semibold text-xs rounded-lg transition-colors disabled:opacity-50"
              >
                {creatingLoading ? 'Creating...' : 'Create'}
              </button>
              <button
                type="button"
                onClick={() => {
                  setCreatingFolder(false);
                  setNewFolderName('');
                }}
                className="px-2.5 py-1.5 text-xs text-slate-400 hover:text-slate-200 hover:bg-slate-800 rounded-lg"
              >
                Cancel
              </button>
            </form>
          )}

          {/* Filter items when list is large */}
          {(folders.length + (allowFiles ? files.length : 0)) > 6 && (
            <div className="relative">
              <Search className="w-3.5 h-3.5 text-slate-500 absolute left-3 top-1/2 -translate-y-1/2" />
              <input
                type="text"
                placeholder={
                  allowFiles
                    ? 'Filter files and folders in current directory...'
                    : 'Filter folders in current directory...'
                }
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                className="w-full bg-slate-950/80 border border-slate-800 rounded-lg pl-8 pr-3 py-1.5 text-xs text-slate-200 placeholder-slate-500 focus:outline-none focus:border-emerald-500/50"
              />
            </div>
          )}

          {error && (
            <div className="p-2.5 rounded-lg bg-rose-500/10 border border-rose-500/20 text-rose-400 text-xs">
              {error}
            </div>
          )}
        </div>

        {/* Folder & Optional File List */}
        <div className="flex-1 overflow-y-auto p-3 min-h-[220px]">
          {loading ? (
            <div className="flex flex-col items-center justify-center py-12 text-slate-500">
              <Loader2 className="w-6 h-6 animate-spin text-emerald-400 mb-2" />
              <span className="text-xs">Loading directory...</span>
            </div>
          ) : filteredFolders.length === 0 && filteredFiles.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-12 text-slate-500 text-center">
              <Folder className="w-8 h-8 text-slate-700 mb-2" />
              <p className="text-xs font-medium text-slate-400">
                {search
                  ? 'No matching items'
                  : allowFiles
                  ? 'This directory is empty'
                  : 'No subfolders in this directory'}
              </p>
              <p className="text-[11px] text-slate-500 mt-1">
                {allowFiles
                  ? 'Navigate to another folder to pick a file or folder to share.'
                  : 'Click "Select This Folder" below to download here, or create a new folder.'}
              </p>
            </div>
          ) : (
            <div className="space-y-3">
              {filteredFolders.length > 0 && (
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5">
                  {filteredFolders.map((folder) => (
                    <button
                      key={folder.path}
                      type="button"
                      onClick={() => loadDirectory(folder.path, showHidden)}
                      className="flex items-center gap-2.5 px-3 py-2.5 rounded-xl bg-slate-950/40 hover:bg-slate-800/80 border border-transparent hover:border-slate-700 text-left transition-colors group"
                    >
                      <Folder className="w-4 h-4 text-amber-400/90 group-hover:text-emerald-400 shrink-0 transition-colors" />
                      <span className="text-xs text-slate-200 truncate flex-1 font-medium">
                        {folder.name}
                      </span>
                      <ChevronRight className="w-3.5 h-3.5 text-slate-600 group-hover:text-slate-300 shrink-0" />
                    </button>
                  ))}
                </div>
              )}

              {allowFiles && filteredFiles.length > 0 && (
                <div>
                  <div className="text-[10px] font-semibold uppercase tracking-wider text-slate-500 px-1 mb-1.5">
                    Files (click to select)
                  </div>
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5">
                    {filteredFiles.map((file) => {
                      const isSelected = selectedFile?.path === file.path;
                      return (
                        <button
                          key={file.path}
                          type="button"
                          onClick={() =>
                            setSelectedFile(isSelected ? null : file)
                          }
                          onDoubleClick={() => {
                            onSelect(file.path);
                            onClose();
                          }}
                          className={`flex items-center gap-2.5 px-3 py-2.5 rounded-xl border text-left transition-colors ${
                            isSelected
                              ? 'bg-emerald-500/15 border-emerald-500/50 text-emerald-200'
                              : 'bg-slate-950/30 hover:bg-slate-800/60 border-transparent hover:border-slate-700 text-slate-300'
                          }`}
                        >
                          <File
                            className={`w-4 h-4 shrink-0 ${
                              isSelected ? 'text-emerald-400' : 'text-sky-400/80'
                            }`}
                          />
                          <div className="min-w-0 flex-1">
                            <div className="text-xs truncate font-medium">
                              {file.name}
                            </div>
                            <div className="text-[10px] text-slate-500">
                              {formatBytes(file.size)}
                            </div>
                          </div>
                          {isSelected && (
                            <Check className="w-3.5 h-3.5 text-emerald-400 shrink-0" />
                          )}
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}
            </div>
          )}
        </div>

        {/* Footer */}
        <div className="px-5 py-3.5 border-t border-slate-800 bg-slate-950/40 flex flex-col sm:flex-row sm:items-center justify-between gap-3 shrink-0">
          <div className="min-w-0 flex-1">
            <span className="block text-[10px] uppercase tracking-wider text-slate-500">
              {selectedFile ? 'Selected File' : 'Selected Folder'}
            </span>
            <p
              className="text-xs font-mono text-slate-200 truncate"
              title={selectedFile ? selectedFile.path : currentPath}
            >
              {selectedFile ? selectedFile.path : currentPath}
            </p>
          </div>
          <div className="flex items-center justify-end gap-2 shrink-0">
            <button
              type="button"
              onClick={onClose}
              className="px-3.5 py-2 text-xs font-medium text-slate-400 hover:text-slate-200 hover:bg-slate-800 rounded-lg transition-colors"
            >
              Cancel
            </button>
            <button
              type="button"
              disabled={(!selectedFile && !currentPath) || loading}
              onClick={() => {
                onSelect(selectedFile ? selectedFile.path : currentPath);
                onClose();
              }}
              className="flex items-center gap-1.5 bg-gradient-to-r from-emerald-500 to-teal-500 hover:from-emerald-600 hover:to-teal-600 text-slate-950 font-semibold px-4 py-2 rounded-lg text-xs shadow-lg shadow-emerald-500/20 transition-all disabled:opacity-50"
            >
              <Check className="w-3.5 h-3.5" />
              <span>{selectedFile ? 'Select This File' : 'Select This Folder'}</span>
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
