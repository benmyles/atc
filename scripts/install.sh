#!/bin/sh
# Install the personal setup guide and binary. Project setup is separate.
set -eu
action=$1
directory=$2
go_tool=${GO:-go}
case "$directory" in
    /*) ;;
    *) echo 'Use an absolute BINDIR.' >&2; exit 2 ;;
esac
target="$directory/atc"
check_owned() {
    if [ -L "$target" ] || [ ! -f "$target" ] ||
       [ "$(stat -c '%u:%h' -- "$target")" != "$(id -u):1" ] ||
       ! "$go_tool" version -m "$target" | awk '$1=="path" && $2=="github.com/benmyles/atc/cmd/atc" {found=1} END{exit !found}'; then
        echo "Expected an owned ATC executable with one link at $target" >&2
        exit 1
    fi
}
# A second ATC install has the same Go package path. Hold the original
# file open through the build and client updates to detect a replacement.
check_unchanged() {
    if [ -L "$target" ] || [ ! "$target" -ef /proc/self/fd/3 ]; then
        echo "The file at $target changed. Inspect it before retrying." >&2
        exit 1
    fi
    check_owned
}
case "$action" in
    uninstall)
        check_owned
        exec 3< "$target"
        # Use this checkout's code, even for a binary predating user skills.
        "$go_tool" run -buildvcs=false ./cmd/atc uninstall --keep-binary
        check_unchanged
        rm -- "$target"
        echo "Removed $target. Private state and project hooks are unchanged."
        ;;
    install)
        mkdir -p -- "$directory"
        replace=false
        if [ -L "$target" ] || [ -e "$target" ]; then
            check_owned
            exec 3< "$target"
            replace=true
        fi
        stage=$(mktemp -d "$directory/.atc-install.XXXXXXXX")
        trap 'rm -f -- "$stage/atc"; rmdir -- "$stage"' EXIT
        "$go_tool" build -trimpath -buildvcs=false -o "$stage/atc" ./cmd/atc
        "$stage/atc" version
        if [ "$replace" = true ]; then check_unchanged; fi
        "$stage/atc" install
        if [ "$replace" = true ]; then
            check_unchanged
            mv -Tf -- "$stage/atc" "$target"
        else
            ln -T -- "$stage/atc" "$target"
        fi
        echo "Installed $target"
        if [ ! "$target" -ef "$(command -v atc || true)" ]; then
            printf 'Put %s first on PATH so agents can find this atc.\n' "$directory"
        fi
        ;;
    *) echo 'Expected install or uninstall.' >&2; exit 2 ;;
esac
