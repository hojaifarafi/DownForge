#!/usr/bin/env bash
#
# Build a Debian (.deb) package for DownForge.
# Installs application files into /opt/downforge with a systemd service.
#
# Usage:
#   ./scripts/build-deb.sh
#   VERSION=1.1.0 ARCH=arm64 ./scripts/build-deb.sh
#
set -euo pipefail
umask 022

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(dirname "$SCRIPT_DIR")"

PKG_NAME="downforge"
VERSION="${VERSION:-1.0.0}"
PORT="${PORT:-27490}"
ARCH="${ARCH:-$(dpkg --print-architecture 2>/dev/null || echo amd64)}"
OUTPUT_DIR="${OUTPUT_DIR:-$PROJECT_ROOT/dist}"
SKIP_FRONTEND_BUILD="${SKIP_FRONTEND_BUILD:-0}"

case "$ARCH" in
  amd64) GOARCH="amd64" ;;
  arm64) GOARCH="arm64" ;;
  armhf) GOARCH="arm" ;;
  i386)  GOARCH="386" ;;
  *)
    echo "❌ Unsupported Debian architecture: $ARCH (supported: amd64, arm64, armhf, i386)"
    exit 1
    ;;
esac

if ! command -v dpkg-deb >/dev/null 2>&1; then
  echo "❌ dpkg-deb not found. Please install dpkg (sudo apt install dpkg)."
  exit 1
fi

STAGE_DIR="$(mktemp -d "${TMPDIR:-/tmp}/downforge-deb-XXXXXX")"
trap 'rm -rf "$STAGE_DIR"' EXIT

PKG_ROOT="$STAGE_DIR/${PKG_NAME}_${VERSION}_${ARCH}"
INSTALL_DIR="$PKG_ROOT/opt/downforge"

echo "📦 Building DownForge Debian package (v${VERSION}, arch=${ARCH})..."

# 1. Build React Frontend
if [ "$SKIP_FRONTEND_BUILD" != "1" ] || [ ! -d "$PROJECT_ROOT/web/dist" ]; then
  echo "🔨 Building React UI..."
  (
    cd "$PROJECT_ROOT/web"
    if [ ! -d "node_modules" ]; then
      npm install
    fi
    npm run build
  )
fi

# 2. Build Go Binary for target Linux architecture
echo "🔨 Compiling Go binary (linux/${GOARCH})..."
mkdir -p "$INSTALL_DIR/web" "$PKG_ROOT/usr/bin" "$PKG_ROOT/lib/systemd/system" "$PKG_ROOT/DEBIAN"
(
  cd "$PROJECT_ROOT"
  CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" go build -ldflags="-s -w" -o "$INSTALL_DIR/downforge" ./cmd/downforge
)
chmod 0755 "$INSTALL_DIR/downforge"

# 3. Copy web/dist and Chrome extension into /opt/downforge
echo "📂 Staging files into /opt/downforge..."
cp -r "$PROJECT_ROOT/web/dist" "$INSTALL_DIR/web/dist"

if [ -d "$PROJECT_ROOT/extension" ]; then
  cp -r "$PROJECT_ROOT/extension" "$INSTALL_DIR/extension"
fi

# 4. Symlink CLI binary into /usr/bin/downforge
ln -s /opt/downforge/downforge "$PKG_ROOT/usr/bin/downforge"

# 5. Desktop entry & icon (if icon exists)
if [ -f "$PROJECT_ROOT/extension/icons/icon128.png" ]; then
  mkdir -p "$PKG_ROOT/usr/share/icons/hicolor/128x128/apps" "$PKG_ROOT/usr/share/applications"
  cp "$PROJECT_ROOT/extension/icons/icon128.png" "$PKG_ROOT/usr/share/icons/hicolor/128x128/apps/downforge.png"
  chmod 0644 "$PKG_ROOT/usr/share/icons/hicolor/128x128/apps/downforge.png"

  cat > "$PKG_ROOT/usr/share/applications/downforge.desktop" <<EOF
[Desktop Entry]
Name=DownForge
Comment=HTTP/HTTPS & BitTorrent Download Manager
Exec=xdg-open http://localhost:${PORT}
Icon=downforge
Terminal=false
Type=Application
Categories=Network;FileTransfer;P2P;
EOF
  chmod 0644 "$PKG_ROOT/usr/share/applications/downforge.desktop"
fi

# 6. Install systemd service unit in /lib/systemd/system/downforge.service
cat > "$PKG_ROOT/lib/systemd/system/downforge.service" <<EOF
[Unit]
Description=DownForge Download Manager Service
After=network.target network-online.target
Wants=network-online.target

[Service]
Type=simple
User=downforge
WorkingDirectory=/opt/downforge
ExecStart=/opt/downforge/downforge -port ${PORT}
Restart=always
RestartSec=5s
LimitNOFILE=65536
Environment=DOWNFORGE_PORT=${PORT}

[Install]
WantedBy=multi-user.target
EOF
chmod 0644 "$PKG_ROOT/lib/systemd/system/downforge.service"

# 7. Calculate Installed-Size (in KiB)
INSTALLED_SIZE="$(du -sk "$PKG_ROOT" | awk '{print $1}')"

# 8. Generate DEBIAN/control
cat > "$PKG_ROOT/DEBIAN/control" <<EOF
Package: ${PKG_NAME}
Version: ${VERSION}
Section: net
Priority: optional
Architecture: ${ARCH}
Installed-Size: ${INSTALLED_SIZE}
Maintainer: DownForge Maintainers <noreply@downforge.local>
Homepage: https://github.com/downforge/downforge
Description: High-performance HTTP/HTTPS and BitTorrent download manager
 DownForge is a self-hosted download manager built with Go and React.
 It runs as a background systemd service installed in /opt/downforge
 and exposes a real-time Web UI on port ${PORT}.
 .
 Features include resumable HTTP/HTTPS downloads, BitTorrent magnet and
 .torrent support, seeding & speed limits, torrent creation/sharing,
 and a bundled Chrome extension located at /opt/downforge/extension.
EOF
chmod 0644 "$PKG_ROOT/DEBIAN/control"

# 9. Generate DEBIAN/postinst
cat > "$PKG_ROOT/DEBIAN/postinst" <<EOF
#!/bin/sh
set -e

if [ "\$1" = "configure" ]; then
  TARGET_USER=""

  # Prefer explicit DOWNFORGE_USER, else the installing sudo user so downloads go into their home/Downloads
  if [ -n "\${DOWNFORGE_USER:-}" ] && id "\$DOWNFORGE_USER" >/dev/null 2>&1; then
    TARGET_USER="\$DOWNFORGE_USER"
  elif [ -n "\${SUDO_USER:-}" ] && [ "\$SUDO_USER" != "root" ] && id "\$SUDO_USER" >/dev/null 2>&1; then
    TARGET_USER="\$SUDO_USER"
  fi

  DROPIN_DIR="/etc/systemd/system/downforge.service.d"
  DROPIN_FILE="\$DROPIN_DIR/user.conf"

  if [ -n "\$TARGET_USER" ]; then
    TARGET_GROUP="\$(id -gn "\$TARGET_USER")"
    mkdir -p "\$DROPIN_DIR"
    cat > "\$DROPIN_FILE" <<UNITEOF
[Service]
User=\$TARGET_USER
Group=\$TARGET_GROUP
UNITEOF
    chmod 0644 "\$DROPIN_FILE"
  else
    # Fallback for headless/root-only installs: dedicated system user
    if ! id -u downforge >/dev/null 2>&1; then
      useradd --system --create-home --home-dir /var/lib/downforge --shell /usr/sbin/nologin downforge
    fi
    rm -f "\$DROPIN_FILE"
  fi

  if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
    systemctl daemon-reload || true
    systemctl enable downforge.service || true
    systemctl restart downforge.service || true
  fi

  echo ""
  echo "✅ DownForge installed in /opt/downforge!"
  echo "   Web UI:           http://localhost:${PORT}"
  echo "   Chrome Extension: /opt/downforge/extension"
  echo "   Service Status:   sudo systemctl status downforge.service"
  echo ""
fi

exit 0
EOF
chmod 0755 "$PKG_ROOT/DEBIAN/postinst"

# 10. Generate DEBIAN/prerm
cat > "$PKG_ROOT/DEBIAN/prerm" <<'EOF'
#!/bin/sh
set -e

if [ "$1" = "remove" ] || [ "$1" = "deconfigure" ]; then
  if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
    systemctl stop downforge.service || true
    systemctl disable downforge.service || true
  fi
elif [ "$1" = "upgrade" ]; then
  if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
    systemctl stop downforge.service || true
  fi
fi

exit 0
EOF
chmod 0755 "$PKG_ROOT/DEBIAN/prerm"

# 11. Generate DEBIAN/postrm
cat > "$PKG_ROOT/DEBIAN/postrm" <<'EOF'
#!/bin/sh
set -e

if [ "$1" = "purge" ]; then
  rm -rf /etc/systemd/system/downforge.service.d
fi

if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
  systemctl daemon-reload || true
fi

exit 0
EOF
chmod 0755 "$PKG_ROOT/DEBIAN/postrm"

chmod 0755 "$PKG_ROOT/DEBIAN" "$PKG_ROOT/DEBIAN/postinst" "$PKG_ROOT/DEBIAN/prerm" "$PKG_ROOT/DEBIAN/postrm"

# 12. Build the .deb package
mkdir -p "$OUTPUT_DIR"
DEB_FILE="$OUTPUT_DIR/${PKG_NAME}_${VERSION}_${ARCH}.deb"
dpkg-deb --build --root-owner-group "$PKG_ROOT" "$DEB_FILE"

echo ""
echo "✅ Debian package created successfully:"
echo "   $DEB_FILE"
echo ""
echo "Install with:"
echo "   sudo apt install ./$(basename "$OUTPUT_DIR")/$(basename "$DEB_FILE")"
echo "   # or: sudo dpkg -i $DEB_FILE"
