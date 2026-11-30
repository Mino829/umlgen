#!/usr/bin/env bash

set -euo pipefail

install_dir="${HOME}/.local/bin"
skip_path_update=false

fail() {
    echo "Error: $*" >&2
    exit 1
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --install-dir)
            [[ $# -ge 2 ]] || fail "--install-dir requires a value"
            install_dir="$2"
            shift 2
            ;;
        --skip-path-update)
            skip_path_update=true
            shift
            ;;
        -h|--help)
            echo "Usage: uninstall-macos.sh [--install-dir PATH] [--skip-path-update]"
            exit 0
            ;;
        *)
            fail "unknown option: $1"
            ;;
    esac
done

case "$install_dir" in
    /*)
        ;;
    *)
        install_dir="${PWD}/${install_dir}"
        ;;
esac

if [[ "$install_dir" == *$'\n'* || "$install_dir" == *'"'* ||
      "$install_dir" == *'`'* || "$install_dir" == *'$'* ]]; then
    fail "the install directory contains unsupported characters"
fi

binary="${install_dir}/umlgen"
if [[ -e "$binary" || -L "$binary" ]]; then
    rm -f -- "$binary"
    echo "Removed umlgen from: ${binary}"
else
    echo "umlgen was not found at: ${binary}"
fi

if [[ "$skip_path_update" == false ]]; then
    profile="${HOME}/.zprofile"
    path_line="export PATH=\"${install_dir}:\$PATH\""
    if [[ -f "$profile" ]] && grep -Fqx -- "$path_line" "$profile"; then
        temp_profile="$(mktemp "${TMPDIR:-/tmp}/umlgen-profile.XXXXXX")"
        trap 'rm -f -- "$temp_profile"' EXIT
        # Drop the installer comment only directly above this directory's
        # line; other install directories keep their own comment and line.
        UMLGEN_PATH_LINE="$path_line" awk '
            BEGIN { path_line = ENVIRON["UMLGEN_PATH_LINE"]; marker = "# Added by umlgen installer" }
            $0 == path_line { pending = 0; next }
            pending { print marker; pending = 0 }
            $0 == marker { pending = 1; next }
            { print }
            END { if (pending) print marker }
        ' "$profile" > "$temp_profile"
        # Rewrite in place so a symlinked profile stays linked and keeps its mode.
        cat -- "$temp_profile" > "$profile"
        rm -f -- "$temp_profile"
        trap - EXIT
        echo "Removed ${install_dir} from PATH in: ${profile}"
        echo "Open a new Terminal window to refresh PATH."
    fi
fi
