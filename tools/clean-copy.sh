# Sourced by the hook and the nightly run: a copy of one commit in /tmp, so that checks neither see nor touch unfinished work.
# shellcheck shell=bash
clean_copy() { # commit; sets $copy
    copy=$(mktemp -d /tmp/bulwarkcp-check.XXXXXX)
    git -C "$root" archive "$1" | tar -x -C "$copy"
    local modules
    for modules in web/node_modules web/codegen/node_modules; do
        [[ ! -d $root/$modules ]] || cp -a "$root/$modules" "$copy/$modules"
    done
}
