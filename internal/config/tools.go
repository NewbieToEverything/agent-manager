package config

// builtinTools is the only source of the manager's own panes. A name here
// is never also a CLI, since a session row stores one name for either.
const builtinTools = `# The terminal tab "t" spawns: a shell in the group's directory, listed
# beside the agents but with nothing running in it. An empty command leaves
# the pane on $SHELL; set one to open a different shell instead.
[tools.terminal]
command = ""
default_status = "idle"
# A generic prompt row (a bare marker, or "yoan@mac ~ %") is where ← can
# hand focus back to the list without costing the shell a keystroke. Up to
# three leading tokens cover user@host-and-path prompts; % and ➜ cover
# stock zsh and oh-my-zsh, and "PS <path>>" covers PowerShell, whose path
# runs into its marker and may hold spaces.
input_prefix = "(?m)^\\s*(?:(?:\\S+\\s+){0,3}[❯>$#›»→%➜]|PS [^\\n>]*>)\\s"
`
