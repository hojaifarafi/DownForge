import React, { useState, useEffect } from 'react';
import {
  X,
  Share2,
  FolderOpen,
  File,
  Loader2,
  Copy,
  Check,
  Download,
  Lock,
  Radio,
} from 'lucide-react';
import { api } from '../services/api';
import { FolderPickerModal } from './FolderPickerModal';

export function ShareTorrentModal({ isOpen, onClose, onSuccess, defaultDir, appConfig }) {
  const [selectedPath, setSelectedPath] = useState('');
  const [trackersText, setTrackersText] = useState('');
  const [comment, setComment] = useState('');
  const [isPrivate, setIsPrivate] = useState(false);
  const [isPickerOpen, setIsPickerOpen] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState(null);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (isOpen) {
      setError('');
      setCopied(false);
    }
  }, [isOpen]);

  if (!isOpen) return null;

  const handleClose = () => {
    setResult(null);
    setSelectedPath('');
    setTrackersText('');
    setComment('');
    setIsPrivate(false);
    setError('');
    setCopied(false);
    onClose();
  };

  const handleCreate = async (e) => {
    e.preventDefault();
    setError('');

    if (!selectedPath.trim()) {
      setError('Please select a file or folder to share.');
      return;
    }

    setLoading(true);
    try {
      const trackers = trackersText
        .split('\n')
        .map((t) => t.trim())
        .filter(Boolean);

      const res = await api.createTorrent({
        path: selectedPath.trim(),
        trackers: trackers.length > 0 ? trackers : undefined,
        comment: comment.trim() || undefined,
        private: isPrivate,
      });

      setResult(res);
      if (onSuccess) onSuccess();
    } catch (err) {
      setError(err.message || 'Failed to create torrent');
    } finally {
      setLoading(false);
    }
  };

  const handleCopyMagnet = async () => {
    if (!result?.magnet_uri) return;
    try {
      await navigator.clipboard.writeText(result.magnet_uri);
      setCopied(true);
      setTimeout(() => setCopied(false), 2500);
    } catch {
      // Fallback selection copy
      const area = document.createElement('textarea');
      area.value = result.magnet_uri;
      document.body.appendChild(area);
      area.select();
      document.execCommand('copy');
      area.remove();
      setCopied(true);
      setTimeout(() => setCopied(false), 2500);
    }
  };

  const seedingDisabledWarning =
    appConfig && (appConfig.disable_upload || !appConfig.enable_seeding);

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/70 backdrop-blur-sm animate-in fade-in duration-200">
      <div className="bg-slate-900 border border-slate-800 rounded-2xl w-full max-w-lg overflow-hidden shadow-2xl">
        {/* Header */}
        <div className="flex items-center justify-between px-6 py-4 border-b border-slate-800">
          <div className="flex items-center gap-2">
            <Share2 className="w-4 h-4 text-purple-400" />
            <h2 className="text-base font-semibold text-white">
              {result ? 'Torrent Ready to Share' : 'Create & Share Torrent'}
            </h2>
          </div>
          <button
            onClick={handleClose}
            className="text-slate-400 hover:text-slate-200 p-1 rounded-lg hover:bg-slate-800 transition-colors"
          >
            <X className="w-5 h-5" />
          </button>
        </div>

        {result ? (
          <div className="p-6 space-y-4">
            <div className="p-3.5 rounded-xl bg-emerald-500/10 border border-emerald-500/20 flex items-start gap-3">
              <Radio className="w-5 h-5 text-emerald-400 shrink-0 mt-0.5" />
              <div className="min-w-0">
                <p className="text-xs font-semibold text-emerald-300">
                  {result.download?.status === 'seeding'
                    ? 'Now Seeding!'
                    : 'Torrent Created (Paused)'}
                </p>
                <p className="text-[11px] text-slate-300 mt-0.5 truncate">
                  {result.download?.name}
                </p>
                <p className="text-[10px] font-mono text-slate-400 mt-1">
                  Info Hash: {result.info_hash}
                </p>
              </div>
            </div>

            {seedingDisabledWarning && (
              <div className="p-3 rounded-xl bg-amber-500/10 border border-amber-500/20 text-amber-300 text-xs">
                Seeding or uploading is currently turned off in Settings. Enable Seeding (and turn off Disable Uploading) in Settings so other computers can download this torrent from you.
              </div>
            )}

            {/* Magnet Link */}
            <div>
              <label className="block text-xs font-medium text-slate-300 mb-1.5">
                Magnet Link
              </label>
              <div className="flex gap-2">
                <input
                  type="text"
                  readOnly
                  value={result.magnet_uri || ''}
                  onClick={(e) => e.target.select()}
                  className="flex-1 bg-slate-950 border border-slate-800 rounded-xl px-3 py-2 text-xs font-mono text-slate-200 focus:outline-none"
                />
                <button
                  type="button"
                  onClick={handleCopyMagnet}
                  className="flex items-center gap-1.5 px-3.5 py-2 bg-slate-800 hover:bg-slate-700 text-slate-100 border border-slate-700 rounded-xl text-xs font-medium transition-colors shrink-0"
                >
                  {copied ? (
                    <>
                      <Check className="w-3.5 h-3.5 text-emerald-400" />
                      <span className="text-emerald-400">Copied</span>
                    </>
                  ) : (
                    <>
                      <Copy className="w-3.5 h-3.5" />
                      <span>Copy</span>
                    </>
                  )}
                </button>
              </div>
            </div>

            {/* Download .torrent button */}
            <div className="flex items-center justify-between gap-3 pt-3 border-t border-slate-800">
              <a
                href={result.torrent_download_url}
                download
                className="flex items-center gap-2 px-4 py-2 bg-purple-500/15 hover:bg-purple-500/25 text-purple-300 border border-purple-500/30 rounded-lg text-xs font-semibold transition-colors"
              >
                <Download className="w-3.5 h-3.5" />
                <span>Download .torrent File</span>
              </a>

              <button
                type="button"
                onClick={handleClose}
                className="bg-gradient-to-r from-emerald-500 to-teal-500 hover:from-emerald-600 hover:to-teal-600 text-slate-950 font-semibold px-4 py-2 rounded-lg text-xs"
              >
                Done
              </button>
            </div>
          </div>
        ) : (
          <form onSubmit={handleCreate} className="p-6 space-y-4">
            {error && (
              <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/20 text-rose-400 text-xs">
                {error}
              </div>
            )}

            {/* File or Folder Picker */}
            <div>
              <label className="block text-xs font-medium text-slate-300 mb-1.5">
                File or Folder to Share
              </label>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => setIsPickerOpen(true)}
                  title={selectedPath || 'Choose a local file or folder'}
                  className="flex-1 min-w-0 flex items-center gap-2.5 bg-slate-950 border border-slate-800 hover:border-slate-700 rounded-xl px-3.5 py-2.5 text-left transition-colors"
                >
                  <File className="w-4 h-4 text-purple-400 shrink-0" />
                  <span
                    className={`text-xs font-mono truncate flex-1 ${
                      selectedPath ? 'text-slate-100' : 'text-slate-500'
                    }`}
                  >
                    {selectedPath || 'Click to choose a file or folder...'}
                  </span>
                </button>
                <button
                  type="button"
                  onClick={() => setIsPickerOpen(true)}
                  className="flex items-center gap-1.5 px-3.5 py-2.5 bg-slate-800 hover:bg-slate-700 text-slate-200 border border-slate-700 rounded-xl text-xs font-medium transition-colors shrink-0"
                >
                  <FolderOpen className="w-4 h-4 text-purple-400" />
                  <span>Browse</span>
                </button>
              </div>
              <p className="text-[10px] text-slate-500 mt-1.5">
                DownForge will hash the selected file or folder, generate a .torrent &amp; magnet link, and start seeding it directly without duplicating files.
              </p>
            </div>

            {/* Optional Custom Trackers */}
            <div>
              <label className="block text-xs font-medium text-slate-300 mb-1.5">
                Trackers <span className="text-slate-500">(Optional, one URL per line)</span>
              </label>
              <textarea
                rows={3}
                placeholder="Leave blank to use default public trackers (DHT & PEX also enabled)"
                value={trackersText}
                onChange={(e) => setTrackersText(e.target.value)}
                className="w-full bg-slate-950 border border-slate-800 rounded-xl px-3.5 py-2 text-xs font-mono text-slate-100 placeholder-slate-500 focus:outline-none focus:border-purple-500/60"
              />
            </div>

            {/* Comment */}
            <div>
              <label className="block text-xs font-medium text-slate-300 mb-1.5">
                Comment <span className="text-slate-500">(Optional)</span>
              </label>
              <input
                type="text"
                placeholder="e.g. Shared via DownForge"
                value={comment}
                onChange={(e) => setComment(e.target.value)}
                className="w-full bg-slate-950 border border-slate-800 rounded-xl px-3.5 py-2 text-xs text-slate-100 placeholder-slate-500 focus:outline-none focus:border-purple-500/60"
              />
            </div>

            {/* Private Torrent Option */}
            <label className="flex items-center gap-3 cursor-pointer">
              <input
                type="checkbox"
                checked={isPrivate}
                onChange={(e) => setIsPrivate(e.target.checked)}
                className="w-4 h-4 rounded border-slate-700 text-purple-500 focus:ring-purple-500/20 bg-slate-950"
              />
              <div>
                <span className="text-xs font-medium text-slate-200 flex items-center gap-1">
                  <Lock className="w-3 h-3 text-slate-400" />
                  Private Torrent
                </span>
                <p className="text-[10px] text-slate-500">
                  Disables DHT/PEX and omits public trackers (requires custom tracker URL above)
                </p>
              </div>
            </label>

            {/* Footer */}
            <div className="flex items-center justify-end gap-3 pt-3 border-t border-slate-800">
              <button
                type="button"
                onClick={handleClose}
                disabled={loading}
                className="px-4 py-2 text-xs font-medium text-slate-400 hover:text-slate-200 hover:bg-slate-800 rounded-lg transition-colors"
              >
                Cancel
              </button>
              <button
                type="submit"
                disabled={loading || !selectedPath}
                className="flex items-center gap-2 bg-gradient-to-r from-purple-500 to-indigo-500 hover:from-purple-600 hover:to-indigo-600 text-white font-semibold px-4 py-2 rounded-lg text-xs shadow-lg shadow-purple-500/20 transition-all disabled:opacity-50"
              >
                {loading ? (
                  <>
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                    <span>Hashing &amp; Creating...</span>
                  </>
                ) : (
                  <>
                    <Share2 className="w-3.5 h-3.5" />
                    <span>Create &amp; Start Seeding</span>
                  </>
                )}
              </button>
            </div>
          </form>
        )}
      </div>

      <FolderPickerModal
        isOpen={isPickerOpen}
        initialPath={selectedPath || defaultDir}
        allowFiles={true}
        title="Select File or Folder to Share"
        onSelect={(pickedPath) => setSelectedPath(pickedPath)}
        onClose={() => setIsPickerOpen(false)}
      />
    </div>
  );
}
