#!/usr/bin/env bash
# PreToolUse hook for the Bash tool: stops commands that name a secret file or
# run a forbidden git or rm command. Exit 0 lets the normal permission rules
# decide; exit 2 blocks the call and shows Claude the reason on stderr.
#
# This is a guard against mistakes, not a security boundary: a script or program
# can still open a file that the command line never names.
# Must run on macOS Bash 3.2. Test: scripts/dev/test-claude-guard.sh

block() {
  printf 'guard-secrets: %s\n' "$1" >&2
  exit 2
}

# Claude Code lets the call proceed on any exit status other than 2, so every
# failure here has to end in block.
command -v jq >/dev/null 2>&1 || block "jq is not installed, so the command cannot be checked."

input="$(cat)" || block "cannot read the hook input."
command_text="$(printf '%s' "$input" | jq -r '.tool_input.command // empty' 2>/dev/null)" ||
  block "cannot parse the hook input."
[[ -z "$command_text" ]] && exit 0

reason="$(
  printf '%s\n' "$command_text" |
    LC_ALL=C GUARD_ROOT="${CLAUDE_PROJECT_DIR:-$PWD}" awk '
function deny(why) { print why; blocked = 1; exit 10 }

function basename_of(p,   n, parts) {
  n = split(p, parts, "/")
  return n ? parts[n] : p
}

# Is this one path (relative, or under the project) a secret?
function secret_path(p, reads,   base, root) {
  p = tolower(p)
  root = tolower(ENVIRON["GUARD_ROOT"])
  if (root != "" && index(p, root "/") == 1) p = substr(p, length(root) + 2)
  sub(/^\$\{?(claude_project_dir|pwd)\}?\//, "", p)
  while (sub(/^\.\.?\//, "", p)) { }
  base = basename_of(p)
  if (base != ".env.example" && base ~ /^\.env($|\.|[*?[])/) return 1
  if (base ~ /^\.e[a-z]?[*?]/) return 1
  if (base ~ /(^|[a-z0-9_*-])\.(pem|key|token)$/) return 1
  if (p ~ /(^|\/)\.(ssh|secrets)($|\/)/) return 1
  if (p ~ /(^|\/)id_(rsa|ed25519|ecdsa|dsa)$/) return 1
  if (p ~ /^data\//) return 1
  if (p == "data" && reads) return 1
  return 0
}

# A word may wrap a path: --file=.env, @.env, HEAD:.env
function check_word(w, reads,   v) {
  if (w ~ /^!/) return
  v = w; sub(/^.*=/, "", v); sub(/^@/, "", v)
  if (secret_path(v, reads)) deny("\"" w "\" is a secret file or directory; do not read, write or pass it to a command.")
  if (sub(/^[^\/:]*:/, "", v) && secret_path(v, reads)) deny("\"" w "\" names a secret file.")
}

# Settings that decide whether commits are signed and the hooks run.
function protected_key(k) {
  return tolower(k) ~ /^(commit\.gpgsign|tag\.gpgsign|core\.hookspath|user\.signingkey|gpg\..*)$/
}

# "git config" may read those settings but not change them.
function check_git_config(w, n, i,   a, k, m, args, writes, reads, key) {
  for (i++; i <= n; i++) {
    a = w[i]
    if (a ~ /^(-f|--file|--type|--blob|--default)$/) { i++; continue }
    if (a ~ /^(--unset|--unset-all|--add|--replace-all|--remove-section|--rename-section)$/) writes = 1
    else if (a ~ /^(-l|--list|--get|--get-all|--get-regexp|--get-urlmatch)$/) reads = 1
    else if (a !~ /^-/) args[++m] = a
  }
  if (args[1] ~ /^(set|unset|rename-section|remove-section)$/) { writes = 1; k = 2 }
  else if (args[1] ~ /^(get|list)$/) return
  else { k = 1; if (!reads && m >= 2) writes = 1 }
  # "git config --list" names no key. Copy to a string first: passing a missing
  # array element to a function is not portable between awk versions.
  key = args[k] ""
  if (writes && (protected_key(key) || key ~ /^(commit|core|gpg|tag|user)$/)) deny("changing the commit signing or git hook settings is not allowed.")
}

function check_git(w, n, i,   sub_cmd, a, k) {
  for (i++; i <= n; i++) {
    a = w[i]
    if (a == "-c" || a == "-C" || a == "--git-dir" || a == "--work-tree" || a == "--namespace") {
      k = w[i + 1]; sub(/=.*/, "", k)
      if (a == "-c" && protected_key(k))
        deny("overriding commit signing or the git hooks is not allowed.")
      i++
    } else if (a !~ /^-/) break
  }
  sub_cmd = w[i]
  if (sub_cmd == "push") deny("git push is not allowed; the owner pushes.")
  if (sub_cmd == "clean") deny("git clean deletes untracked files and is not allowed.")
  if (sub_cmd == "config") check_git_config(w, n, i)
  for (i++; i <= n; i++) {
    a = w[i]
    if (sub_cmd == "add" && (a ~ /^-[a-zA-Z]*A/ || a ~ /^(--all|--no-ignore-removal|\.|\.\/|:\/|\*)$/))
      deny("git add " a " stages everything; stage the exact paths you changed.")
    if (sub_cmd == "reset" && a == "--hard") deny("git reset --hard discards work and is not allowed.")
    if (sub_cmd == "commit" && a ~ /^-[aesvqpioz]*n/) deny("git commit -n skips the hooks and is not allowed.")
  }
}

function check_rm(w, n, i,   a, r, f) {
  for (i++; i <= n; i++) {
    a = w[i]
    if (a == "--") break
    if (a == "--recursive" || a ~ /^-[a-zA-Z]*[rR]/) r = 1
    if (a == "--force" || a ~ /^-[a-zA-Z]*f/) f = 1
  }
  if (r && f) deny("recursive forced removal (rm -rf) is not allowed.")
}

function check_segment(w, n, depth,   i, cmd, a, reads, skip, j, rest) {
  if (!n) return
  # The escape in .githooks/pre-commit is for people, not for Claude.
  for (i = 1; i <= n; i++)
    if (w[i] ~ /^CHANGELOG_CHECK=/) deny("skipping the ChangeLogAI.md check is left to the owner.")
  # Skip assignments, keywords and wrappers to find the command name.
  for (i = 1; i <= n; i++) {
    a = basename_of(w[i])
    if (w[i] ~ /^[A-Za-z_][A-Za-z0-9_]*=/) { check_word(w[i], 0); continue }
    if (a ~ /^(sudo|env|command|builtin|exec|nohup|time|nice|stdbuf|timeout|xargs|then|do|else|elif|if|while|until|noglob|\{|!)$/) continue
    if (i > 1 && (w[i] ~ /^-/ || w[i] ~ /^[0-9]+[smhd]?$/)) continue
    break
  }
  if (i > n) return
  cmd = basename_of(w[i])

  for (j = i + 1; j <= n; j++)
    if (w[j] == "--no-verify" || w[j] == "--no-gpg-sign") deny(w[j] " is not allowed: hooks and commit signing stay on.")

  if (cmd ~ /^(bash|sh|zsh|dash|ksh)$/)
    for (j = i + 1; j < n; j++)
      if (w[j] ~ /^-[a-z]*c$/) { scan(w[j + 1], depth + 1); break }
  if (cmd == "eval") {
    for (j = i + 1; j <= n; j++) rest = rest " " w[j]
    scan(rest, depth + 1)
  }
  if (cmd == "git") check_git(w, n, i)
  if (cmd == "rm") check_rm(w, n, i)
  if (cmd == "rg")
    for (j = i + 1; j <= n; j++) {
      if (w[j] == "--") break
      if (w[j] ~ /^(--no-ignore|--unrestricted|--pre($|=))/ || w[j] ~ /^-[a-zA-Z.]*u/)
        deny("rg " w[j] " can search ignored secret files or run a program.")
    }

  reads = (cmd ~ /^(cat|head|tail|less|more|grep|egrep|fgrep|rg|find|ls|cd|cp|mv|tar|zip|rsync|scp|sqlite3|strings|xxd|od|source|\.)$/)
  # The first plain argument of these is a pattern or a filter, not a path.
  skip = (cmd ~ /^(grep|egrep|fgrep|rg|sed|awk|jq|yq)$/)
  for (j = i + 1; j <= n; j++) {
    if (w[j] ~ /^(-e|-f|--regexp|--file)$/) skip = 0
    if (w[j] ~ /^(-g|--glob|--iglob)$/ && w[j + 1] ~ /^!/) { j++; continue }
    if (skip && w[j] !~ /^-/) { skip = 0; continue }
    check_word(w[j], reads)
  }
}

# Split a command line into words and segments, respecting quotes.
function scan(s, depth, keep_hash,   w, n, i, c, d, word, has, len, inner, at, redir) {
  if (depth > 4) deny("command is nested too deeply to check.")
  len = length(s)
  for (i = 1; i <= len; i++) {
    c = substr(s, i, 1)
    if (c == "\\") {
      d = substr(s, ++i, 1)
      if (d != "\n") { word = word d; has = 1 }
    } else if (c == "\047") {
      for (i++; i <= len && (d = substr(s, i, 1)) != "\047"; i++) word = word d
      has = 1
    } else if (c == "\"") {
      inner = ""
      for (i++; i <= len && (d = substr(s, i, 1)) != "\""; i++) {
        if (d == "\\" && index("\"\\$`", substr(s, i + 1, 1))) d = substr(s, ++i, 1)
        inner = inner d
      }
      # "$(...)" and backticks run even inside double quotes.
      at = match(inner, /\$\(|`/)
      # The rest of the quoted text comes along, where "#" starts no comment.
      if (at) scan(substr(inner, at), depth + 1, 1)
      word = word inner; has = 1
    } else if (c == "#" && !has && !keep_hash) {
      # A comment runs to the end of the line; a quote in it opens nothing.
      while (i < len && substr(s, i + 1, 1) != "\n") i++
    } else if (c == " " || c == "\t" || c == "<" || c == ">") {
      if (has) { if (redir) { check_word(word, 1); redir = 0 } else w[++n] = word }
      word = ""; has = 0
      # "< file" reads the file, wherever it stands; it is not an argument.
      # "<<" and "<<<" are followed by a delimiter or text, not a file.
      if (c == "<") {
        if (substr(s, i + 1, 1) == "<") { while (substr(s, i + 1, 1) == "<") i++ }
        else redir = 1
      }
    } else if (index(";|&()`\n", c)) {
      if (has) { if (redir) check_word(word, 1); else w[++n] = word }
      word = ""; has = 0; redir = 0
      check_segment(w, n, depth)
      n = 0
    } else { word = word c; has = 1 }
  }
  if (has) { if (redir) check_word(word, 1); else w[++n] = word }
  check_segment(w, n, depth)
}

# The "<<word" that starts a heredoc on this line, or "". Quotes, comments and
# arithmetic hide "<<", and may span lines, so the open ones are kept in "open":
# s and e (single quotes), d (double), p and b (parentheses and backticks, where
# commands run again), A (arithmetic) and a (a parenthesis inside it). Unsure cases report no heredoc, so the
# lines that follow are checked as commands.
function heredoc_start(line,   i, len, c, top, rest, found) {
  len = length(line)
  for (i = 1; i <= len; i++) {
    c = substr(line, i, 1)
    top = substr(open, length(open))
    rest = substr(line, i)
    if (top == "s") {
      if (c == "\047") open = substr(open, 1, length(open) - 1)
    } else if (c == "\\") i++
    else if (top == "e") {
      if (c == "\047") open = substr(open, 1, length(open) - 1)
    } else if (index(rest, "$((") == 1) { open = open "A"; i += 2 }
    else if (index(rest, "$(") == 1) { open = open "p"; i++ }
    else if (c == "`") open = (top == "b") ? substr(open, 1, length(open) - 1) : open "b"
    else if (top == "d") {
      if (c == "\"") open = substr(open, 1, length(open) - 1)
    } else if (top == "A" || top == "a") {
      if (c == "(") open = open "a"
      else if (top == "a" && c == ")") open = substr(open, 1, length(open) - 1)
      else if (top == "A" && index(rest, "))") == 1) {
        open = substr(open, 1, length(open) - 1); i++
      }
    } else if (c == "\"") open = open "d"
    else if (index(rest, "$\047") == 1) { open = open "e"; i++ }
    else if (c == "\047") open = open "s"
    else if (index(rest, "((") == 1) { open = open "A"; i++ }
    else if (c == "(") open = open "p"
    else if (c == ")" && top == "p") open = substr(open, 1, length(open) - 1)
    else if (c == "#" && (i == 1 || index(" \t;|&(", substr(line, i - 1, 1)))) break
    else if (index(rest, "<<<") == 1) i += 2
    else if (found == "" && match(rest, /^<<-?[ \t]*[\047"\\]?[A-Za-z_][A-Za-z0-9_]*/)) {
      found = substr(rest, 1, RLENGTH)
      # Step over the opening quote of the delimiter, and its closing one.
      i += RLENGTH - 1
      if (found ~ /[\047"][A-Za-z0-9_]*$/) i++
    }
  }
  return found
}

# A heredoc body is data, not commands, unless a shell reads it.
{
  if (delim != "") {
    t = $0; sub(/^\t+/, "", t)
    if (t == delim) delim = ""
    else if (keep || (!quoted && $0 ~ /\$\(|`/)) text = text $0 "\n"
    next
  }
  text = text $0 "\n"
  delim = heredoc_start($0)
  if (delim != "") {
    quoted = (delim ~ /[\047"\\]/)
    sub(/^.*<<-?[ \t]*[\047"\\]?/, "", delim)
    keep = ($0 ~ /(^|[;|&( \t\/])(bash|sh|zsh|dash|ksh)([ \t]|$)/)
  }
}

END { if (!blocked) scan(text, 0) }
'
)"
status=$?

[[ $status -eq 0 ]] && exit 0
[[ $status -eq 10 ]] && block "Blocked: $reason"
block "the check itself failed (awk exit $status), so the command is blocked."
