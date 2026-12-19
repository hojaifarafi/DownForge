#!/usr/bin/env bash
#
# DownForge Service Installer for Linux (systemd)
# Installs all application files into /opt/downforge
#
set -e

if [ "$EUID" -ne 0 ]; then
  echo "❌ Please run this script with sudo or as root: sudo ./scripts/install-service.sh"
  exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(dirname "$SCRIPT_DIR")"
INSTALL_DIR="/opt/downforge"
BINARY_SRC="$PROJECT_ROOT/downforge"
TARGET_BIN="$INSTALL_DIR/downforge"
SYMLINK_BIN="/usr/local/bin/downforge"
SERVICE_SRC="$SCRIPT_DIR/downforge.service"
SERVICE_DEST="/etc/systemd/system/downforge.service"
ACTUAL_USER="${SUDO_USER:-$USER}"

echo "🔨 Building React UI..."
cd "$PROJECT_ROOT/web"
if [ ! -d "node_modules" ]; then
  npm install
fi
npm run build

echo "🔨 Building DownForge Go binary..."
cd "$PROJECT_ROOT"
go build -ldflags="-s -w" -o "$BINARY_SRC" ./cmd/downforge

echo "📦 Installing DownForge into $INSTALL_DIR..."
mkdir -p "$INSTALL_DIR/web"
cp -f "$BINARY_SRC" "$TARGET_BIN"
chmod 0755 "$TARGET_BIN"

rm -rf "$INSTALL_DIR/web/dist"
cp -r "$PROJECT_ROOT/web/dist" "$INSTALL_DIR/web/dist"

if [ -d "$PROJECT_ROOT/extension" ]; then
  rm -rf "$INSTALL_DIR/extension"
  cp -r "$PROJECT_ROOT/extension" "$INSTALL_DIR/extension"
fi

ln -sfn "$TARGET_BIN" "$SYMLINK_BIN"

echo "⚙️ Configuring systemd unit for user: $ACTUAL_USER..."
sed -e "s/%i/$ACTUAL_USER/g" "$SERVICE_SRC" > "$SERVICE_DEST"
chmod 0644 "$SERVICE_DEST"

echo "🔄 Reloading systemd daemon..."
systemctl daemon-reload

echo "🚀 Enabling and starting downforge.service..."
systemctl enable downforge.service
systemctl restart downforge.service

echo "✅ DownForge is now installed in $INSTALL_DIR and running as a systemd service!"
echo "   Install Dir: $INSTALL_DIR"
echo "   CLI Symlink: $SYMLINK_BIN"
echo "   Extension:   $INSTALL_DIR/extension"
echo "   Status:      sudo systemctl status downforge.service"
echo "   Web UI:      http://localhost:27490"
