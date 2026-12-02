#!/bin/sh
# Open one of demo/scenes/* as a live screen against seed data, so what the app
# does in a situation is settled by looking at it rather than argued about.
#
# A scene is a directory holding what it changes about the shared fixture: the
# argv second-look is run with, a prepared review, its conversations, extra gh
# routes, and any seed those routes name. The checkout is rebuilt every run and
# kept afterwards, so what the screen wrote back is readable at
# demo/.work/<scene>/.second-look/.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
name=${1:-}
scene=$here/scenes/$name

if [ -z "$name" ] || [ ! -f "$scene/scene.conf" ]; then
  echo "usage: $(basename "$0") <scene>" >&2
  for f in "$here"/scenes/*/scene.conf; do
    dir=$(dirname "$f")
    printf '  %-16s %s\n' "$(basename "$dir")" "$(sed -n 's/^about=//p' "$f")" >&2
  done
  exit 2
fi

args=$(sed -n 's/^args=//p' "$scene/scene.conf")

go build -o "$here/../second-look" "$here/../cmd/second-look"

work=$here/.work/$name
rm -rf "$work"
mkdir -p "$work"
cp -R "$here/fixture/.second-look" "$work/"

# A scene brings a prepared review under whichever name it wants staged, and one
# that brings none reads the fixture's, which is what the queue scenes want.
if [ -f "$scene/review.toml" ]; then
  cp "$scene/review.toml" "$work/.second-look/pr-2.toml"
fi

# A scene wanting more than the fixture's one staged review brings the rest,
# and the pull request context to draw under each, keyed by head commit like
# the cache itself is.
if [ -d "$scene/staged" ]; then
  cp -p "$scene"/staged/*.toml "$work/.second-look/"

  # A file a TOML checker must not see carries .broken and lands under its
  # plain name: an unparsable staged review is a state worth drawing.
  for f in "$scene"/staged/*.broken; do
    if [ -e "$f" ]; then
      cp -p "$f" "$work/.second-look/$(basename "$f" .broken)"
    fi
  done
fi

if [ -d "$scene/about" ]; then
  cp "$scene"/about/*.json "$work/.second-look/about/"
fi

# A scene comparing against an earlier round brings that round's cached diff,
# since the round is only readable where its patch is on disk.
if [ -d "$scene/diff" ]; then
  cp "$scene"/diff/*.patch "$work/.second-look/diff/"
fi

# A scene too big to check in writes its seed instead, into the cache directory.
if [ -x "$scene/seed.sh" ]; then
  "$scene/seed.sh" "$work/.second-look"
fi

if [ -f "$scene/no-review" ]; then
  rm -f "$work"/.second-look/pr-*.toml
fi

if [ -f "$scene/threads.json" ]; then
  for recorded in "$work"/.second-look/threads/*.json; do
    cp "$scene/threads.json" "$recorded"
  done
fi

cd "$work"
git init -q .
git -c user.name=demo -c user.email=demo@example.invalid commit -q --allow-empty -m "the demo's own history"
git remote add origin https://github.com/KyleKing/second-look.git

# A language server would load this throwaway checkout and draw a count nobody
# recorded. The override turns the checker pass off the same way a laptop
# without one does.
mkdir -p "$work/config/second-look"

# A scene that keeps reading rules or an agent command brings them as config of
# its own. It goes first, because a top-level key after the override's table
# would land inside it.
if [ -f "$scene/config.toml" ]; then
  cp "$scene/config.toml" "$work/config/second-look/config.toml"
else
  : > "$work/config/second-look/config.toml"
fi

cat >> "$work/config/second-look/config.toml" <<'CONF'
[[server]]
name = "none"
command = ["second-look-no-such-language-server"]
extensions = [".go", ".js", ".py", ".ts", ".tsx"]
CONF

# A fresh home is a first launch, which opens on the welcome card until a key
# dismisses it, so every scene would start behind it and the first key a tape
# sends would be spent closing it. The coach ledger marks the reader as one who
# has been here before; a scene about the first launch brings a first-run file.
if [ ! -f "$scene/first-run" ]; then
  mkdir -p "$work/home/.local/state/second-look"
  printf '{"first":"2026-01-01T00:00:00Z","welcomed":"2026-01-01T00:00:00Z"}\n' \
    > "$work/home/.local/state/second-look/coach.json"
fi

# The scene's own seeds are searched before the shared ones, so overriding an
# answer is dropping a file of the same name into the scene.
# mise's shims (jj, ast-grep) read their config and trust from under HOME, so the fresh one keeps them pointed at the real ones.
mise_config="${MISE_CONFIG_DIR:-${XDG_CONFIG_HOME:-$HOME/.config}/mise}"
mise_data="${MISE_DATA_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/mise}"
mise_state="${MISE_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/mise}"
# shellcheck disable=SC2086 # args is a command line, so it has to split
HOME="$work/home" XDG_CONFIG_HOME="$work/config" SEED="$scene $here/fixture" \
  MISE_CONFIG_DIR="$mise_config" MISE_DATA_DIR="$mise_data" MISE_STATE_DIR="$mise_state" \
  PATH="$here/forge:$PATH" "$here/../second-look" $args
