# Source this file, then pass the absolute path to the extracted executable.
ratel_enable_ra() {
    if command -v ra >/dev/null 2>&1; then printf '%s\n' 'ra is already in use.' >&2; return 1; fi
    case "$1" in /*/ratel|/*/ratel.exe) ;; *) printf '%s\n' 'Select the absolute extracted Ratel executable.' >&2; return 2;; esac
    [ -x "$1" ] && [ "$("$1" --version)" = "0.1.0" ] || return 1
    # Quote the shell alias body, including literal apostrophes in the directory.
    _ratel_target=$(printf '%s' "$1" | sed "s/'/'\\\\''/g") || return 1
    alias ra="command '$_ratel_target'" || return 1
    _ratel_owner=$(alias ra)
}
ratel_disable_ra() {
    if [ -n "${_ratel_owner-}" ] && [ "$(alias ra 2>/dev/null)" = "$_ratel_owner" ]; then unalias ra; fi
    unset _ratel_owner _ratel_target
}
