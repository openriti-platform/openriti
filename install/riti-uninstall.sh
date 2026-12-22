#!/bin/bash
# Based on Deno and nvm uninstaller: Copyright 2023 the Deno authors. All rights reserved. MIT license.
# Keep this script simple and easily auditable.
set -e

main() {
    local RITI_DIR=~/.riti
    local RITI_BIN_DIR=$RITI_DIR/bin
    local RITI_CLI_EXEC=$RITI_BIN_DIR/riti

    echo "Uninstalling riti..."

    # 1. Check if riti is installed
    if [ ! -d "$RITI_DIR" ]; then
        echo "riti does not appear to be installed (directory $RITI_DIR not found)"
        exit 1
    fi

    # 2. Remove riti binaries and directory
    echo "Removing riti binaries and directories..."
    rm -rf "$RITI_DIR"

    # 3. Clean up profile file
    local PROFILE=$(detect_profile)

    if [ -z "$PROFILE" ]; then
        echo "No profile detected"
        echo "If you manually added riti to your PATH, please remove these lines from your shell profile:"
        echo "export RITI_DIR=$RITI_DIR"
        echo "export PATH=$RITI_DIR/bin:\${PATH}"
        echo "[ -f \$RITI_DIR/bin/riti-completion ] && source \$RITI_DIR/bin/riti-completion"
    else
        echo "Detected profile: $PROFILE"
        echo "Cleaning up $PROFILE..."

        # Create backup of profile file
        cp "$PROFILE" "${PROFILE}.bak.$(date +%Y%m%d%H%M%S)"

        # Remove riti-related lines
        grep -v "RITI_DIR" "$PROFILE" | grep -v "riti-completion" > "${PROFILE}.tmp"
        mv "${PROFILE}.tmp" "$PROFILE"

        # Fix PATH to remove riti path
        sed -i.bak "s|$RITI_BIN_DIR:||g" "$PROFILE"
        rm -f "${PROFILE}.bak"

        echo "Removed riti references from $PROFILE"
    fi

    # 4. Verify uninstallation
    if [ -d "$RITI_DIR" ]; then
        echo "Warning: Could not completely remove $RITI_DIR"
    else
        echo "riti was uninstalled successfully 🎉"
        echo "To complete the uninstallation, please restart your terminal or run: source $PROFILE"
    fi
}

detect_profile() {
    if [ "${PROFILE-}" = '/dev/null' ]; then
        # the user has specifically requested NOT to touch their profile
        return
    fi

    if [ -n "${PROFILE}" ] && [ -f "${PROFILE}" ]; then
        echo "${PROFILE}"
        return
    fi

    local DETECTED_PROFILE
    DETECTED_PROFILE=''

    if [ "${SHELL#*bash}" != "$SHELL" ]; then
        if [ -f "$HOME/.bashrc" ]; then
            DETECTED_PROFILE="$HOME/.bashrc"
        elif [ -f "$HOME/.bash_profile" ]; then
            DETECTED_PROFILE="$HOME/.bash_profile"
        fi
    elif [ "${SHELL#*zsh}" != "$SHELL" ]; then
        if [ -f "$HOME/.zshrc" ]; then
            DETECTED_PROFILE="$HOME/.zshrc"
        elif [ -f "$HOME/.zprofile" ]; then
            DETECTED_PROFILE="$HOME/.zprofile"
        fi
    fi

    if [ -z "$DETECTED_PROFILE" ]; then
        if [ -f "$HOME/.profile" ]; then
            DETECTED_PROFILE="$HOME/.profile"
        elif [ -f "$HOME/.bashrc" ]; then
            DETECTED_PROFILE="$HOME/.bashrc"
        elif [ -f "$HOME/.bash_profile" ]; then
            DETECTED_PROFILE="$HOME/.bash_profile"
        elif [ -f "$HOME/.zshrc" ]; then
            DETECTED_PROFILE="$HOME/.zshrc"
        elif [ -f "$HOME/.zprofile" ]; then
            DETECTED_PROFILE="$HOME/.zprofile"
        fi
    fi

    if [ ! -z "$DETECTED_PROFILE" ]; then
        echo "$DETECTED_PROFILE"
    fi
}

# Display a confirmation prompt
confirm_uninstall() {
    read -p "Are you sure you want to uninstall riti? [y/N] " -n 1 -r
    echo
    if [[ ! $REPLY =~ ^[Yy]$ ]]; then
        echo "Uninstallation cancelled."
        exit 0
    fi
}

# Ask for confirmation before proceeding
confirm_uninstall

# Run the main function
main "$@"
unset -f main detect_profile confirm_uninstall
