#!/bin/bash
# Based on Deno and nvm installer: Copyright 2023 the Deno authors. All rights reserved. MIT license.
# TODO(everyone): Keep this script simple and easily auditable.
set -e

getArchitecture() {
    local ARCH=$(uname -m | tr '[:upper:]' '[:lower:]')
    if [[ "$ARCH" == "x86_64" ]]; then
        echo "amd64"
    elif [[ "$ARCH" == "i386" ]]; then
        echo "386"
    elif [[ "$ARCH" == "arm64" || "$ARCH" == "aarch64" ]]; then
        echo "arm64"
    elif [[ "$ARCH" == "arm" ]]; then
        echo "arm"
    else
        echo "Unsupported architecture: $ARCH"
        exit 1
    fi
}

main() {
    local OS=$(uname -s | tr '[:upper:]' '[:lower:]')
    local ARCH=$(getArchitecture)
    local SHELL_TYPE=$(basename $SHELL)
    local RITI_DIR=~/.riti
    local RITI_BIN_DIR=$RITI_DIR/bin
    local RITI_CLI_EXEC=$RITI_BIN_DIR/riti
    local DIST_DIR="dist/riti"

    mkdir -p $RITI_BIN_DIR

    # Check if dist directory exists
    if [ ! -d "$DIST_DIR" ]; then
        echo "Error: dist directory not found. Please run 'make dist-all' first."
        exit 1
    fi

    # Check if binary exists for current platform
    local PLATFORM_DIR="$DIST_DIR/$OS-$ARCH"
    if [ ! -d "$PLATFORM_DIR" ]; then
        echo "Error: No binary found for $OS-$ARCH platform"
        exit 1
    fi

    echo "Installing riti..."
    echo "Copying executable from dist directory..."

    cp "$PLATFORM_DIR/riti" "$RITI_CLI_EXEC"
    chmod +x "$RITI_CLI_EXEC"

    cd $RITI_BIN_DIR
    touch ./riti-completion

    ./riti completion $SHELL_TYPE > ./riti-completion
    chmod +x ./riti-completion

    local PROFILE=$(detect_profile)

    if [ -z $PROFILE ]; then
        echo "No profile detected"
        echo "Please add the following lines at the beginning of your shell profile:"
        echo "export RITI_DIR=$RITI_DIR"
        echo "export PATH=$RITI_DIR/bin:\${PATH}"
        echo "[ -f \$RITI_DIR/bin/riti-completion ] && source \$RITI_DIR/bin/riti-completion"
    else
        echo "Detected profile: $PROFILE"
        if ! grep -qc "$RITI_DIR" "$PROFILE"; then
            echo "Adding riti to PATH in $PROFILE"
            # Add to beginning of PATH to take precedence
            sed -i.bak "1i\\
export RITI_DIR=$RITI_DIR\\
export PATH=$RITI_DIR/bin:\${PATH}\\
[ -f \$RITI_DIR/bin/riti-completion ] && source \$RITI_DIR/bin/riti-completion
" "$PROFILE"
            rm "${PROFILE}.bak"
        else
            echo "riti is already in PATH"
        fi
    fi

    # Add verification step
    echo "Verifying installation..."
    if [ -x "$RITI_CLI_EXEC" ]; then
        echo "riti was installed successfully 🎉"

        # Try to update PATH in current session
        export RITI_DIR=$RITI_DIR
        export PATH=$RITI_DIR/bin:${PATH}

        # Check if it's accessible in current session
        if command -v riti >/dev/null 2>&1; then
            echo "riti is ready to use in your current terminal session"
        else
            echo "To use riti in this terminal session, please run:"
            if [ -n "$PROFILE" ]; then
                echo "  source $PROFILE"
            else
                echo "  export PATH=$RITI_DIR/bin:\$PATH"
            fi
            echo "Or start a new terminal session"
        fi
    else
        echo "Warning: Installation may have failed. The executable at $RITI_CLI_EXEC is not found or not executable."
        echo "Please check the error messages above and try again."
    fi
}


detect_profile() {
    if [ "${PROFILE-}" = '/dev/null' ]; then
        # the user has specifically requested NOT to touch their profile
        return
    fi

    if [ -n "${PROFILE}" ] && [ -f "${PROFILE}" ]; then
        nvm_echo "${PROFILE}"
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


main "$@"
unset -f main detect_profile getArchitecture
