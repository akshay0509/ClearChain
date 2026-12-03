#!/usr/bin/env bash
set -euo pipefail

SERVICE_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
cd "$SERVICE_DIR"

services=(
  banksim
  operator
  bankadapter
  aggregator
  watcher
  switch-1
  switch-2
  dashboard
)

commands=(
  "./bin/banksim -notify http://localhost:9103/credited -healthy-fail-rate 0"
  "./bin/operator"
  "./bin/bankadapter"
  "./bin/aggregator"
  "./bin/watcher"
  "./bin/switch -name switch-1 -addr :9100"
  "./bin/switch -name switch-2 -addr :9110 -propose=false"
  "./bin/dashboard"
)

executables=(
  ./bin/setup
  ./bin/banksim
  ./bin/operator
  ./bin/bankadapter
  ./bin/aggregator
  ./bin/watcher
  ./bin/switch
  ./bin/dashboard
)

missing=()
for executable in "${executables[@]}"; do
  if [[ ! -x "$executable" ]]; then
    missing+=("$executable")
  fi
done
if ((${#missing[@]})); then
  printf 'Cannot start services; binaries are missing or not executable:\n' >&2
  printf '  %s\n' "${missing[@]}" >&2
  printf '\nBuild them first with: go build -o bin/ ./cmd/...\n' >&2
  exit 1
fi

port_open() {
  (exec 3<>"/dev/tcp/127.0.0.1/$1") >/dev/null 2>&1
}

busy_ports=()
for port in 8080 9100 9101 9102 9103 9104 9105 9110; do
  if port_open "$port"; then
    busy_ports+=("$port")
  fi
done
if ((${#busy_ports[@]})); then
  printf 'Cannot start services; these ports are already in use: %s\n' "${busy_ports[*]}" >&2
  printf 'Stop the existing services or scenario, then retry.\n' >&2
  exit 1
fi

if [[ -n "${WSL_DISTRO_NAME:-}" ]] && command -v wt.exe >/dev/null 2>&1; then
  terminal_backend=wsl-windows-terminal
elif command -v gnome-terminal >/dev/null 2>&1; then
  terminal_backend=gnome-terminal
elif command -v konsole >/dev/null 2>&1; then
  terminal_backend=konsole
elif command -v xfce4-terminal >/dev/null 2>&1; then
  terminal_backend=xfce4-terminal
elif command -v xterm >/dev/null 2>&1; then
  terminal_backend=xterm
else
  printf 'No supported terminal launcher found.\n' >&2
  printf 'Use WSL with Windows Terminal, or install gnome-terminal, konsole, xfce4-terminal, or xterm.\n' >&2
  exit 1
fi

printf 'Preparing ledger state before starting services...\n'
if ! ./bin/setup; then
  printf 'Cannot start services because ledger setup failed.\n' >&2
  exit 1
fi

launch_service() {
  local title=$1
  local command=$2
  local quoted_dir
  local wrapped

  printf -v quoted_dir '%q' "$SERVICE_DIR"
  wrapped="cd $quoted_dir && $command
rc=\$?
printf '\\nService exited with status %s.\\n' \"\$rc\"
read -r -p 'Press Enter to close this terminal...' _ || true
exit \"\$rc\""

  case "$terminal_backend" in
    wsl-windows-terminal)
      wt.exe -w -1 new-tab --title "$title" wsl.exe -d "$WSL_DISTRO_NAME" -- bash -lc "$wrapped" >/dev/null 2>&1 &
      ;;
    gnome-terminal)
      gnome-terminal --title="$title" -- bash -lc "$wrapped" >/dev/null 2>&1 &
      ;;
    konsole)
      konsole --new-window --title "$title" -e bash -lc "$wrapped" >/dev/null 2>&1 &
      ;;
    xfce4-terminal)
      xfce4-terminal --title="$title" --command="bash -lc $(printf '%q' "$wrapped")" >/dev/null 2>&1 &
      ;;
    xterm)
      xterm -T "$title" -e bash -lc "$wrapped" >/dev/null 2>&1 &
      ;;
  esac
}

for index in "${!services[@]}"; do
  launch_service "${services[$index]}" "${commands[$index]}"
  printf 'Opened terminal for %s\n' "${services[$index]}"
done

printf '\nAll eight service terminals were requested. Keep the network and contracts running.\n'
