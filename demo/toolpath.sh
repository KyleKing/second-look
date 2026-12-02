#!/usr/bin/env bash
# Prints a PATH prefix holding the real binaries behind mise's shims, which stop working once HOME or XDG moves.
for tool in ast-grep go gopls jj; do
  bin=$(mise which "$tool" 2>/dev/null || type -ap "$tool" | grep -v /mise/shims/ | head -1)
  if [ -n "$bin" ]; then printf '%s:' "$(dirname "$bin")"; fi
done
