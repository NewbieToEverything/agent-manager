#!/bin/bash
# Installs the tmux and fish of Homebrew and packs them into $LAYERS/mux.
set -euo pipefail
brew update
export HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_INSTALL_CLEANUP=1
python tools/ci-env/layer.py snapshot --out "$RUNNER_TEMP/before-mux.json" "$(brew --prefix)"
brew install tmux fish
python tools/ci-env/layer.py pack --out "$LAYERS/mux" --since "$RUNNER_TEMP/before-mux.json"
