# Easy Media Share CLI (`ems`)

Native, zero-dependency multiplatform client for **macOS**, **Linux**, and **Windows**.
Uploads files directly to your Easy Media Share server using the resumable `tus` protocol, copies the public link to your clipboard, and displays a native OS notification.

## Build

From the repository root:

```bash
# Build for your current OS -> bin/ems
make build-cli

# Cross-compile for macOS (arm64/amd64), Linux (amd64/arm64), and Windows (amd64)
make build-cli-all
```

## Setup (1 minute)

1. Open Easy Media Share in your browser and go to **Native & Tokens** (`/devices`).
2. Create a Personal Access Token (e.g. `MacBook Pro`).
3. Sign in from your terminal:

```bash
ems login --server https://share.example.com --token ems_...
```

4. *(Optional)* Add right-click context menu integration at user level (no root/admin required):

```bash
ems install-integration
```

- **macOS**: Adds Finder **Quick Actions → Share with Easy Media Share** (`~/Library/Services/`).
- **Linux**: Adds **Nautilus** script, **KDE Dolphin** ServiceMenu, and XDG "Open With" entry (`~/.local/share/`).
- **Windows**: Adds Explorer right-click entry (`HKCU\Software\Classes\*\shell\EasyMediaShare`) and **Send to → Easy Media Share**.

## Usage

```bash
ems share photo.jpg video.mp4
ems share --title "Weekend trip" --expires 24h ./folder
ems list
ems status
```

## Clean Uninstall

If you ever want to remove the native integration completely:

```bash
ems uninstall-integration
ems logout
```

Then delete the `ems` binary and revoke the token in the web UI. Zero system-wide modifications remain.
