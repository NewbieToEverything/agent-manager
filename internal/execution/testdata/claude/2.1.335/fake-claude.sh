# Replays frames captured from Claude Code 2.1.335 with a UserPromptSubmit
# hook of the user's that takes DELAY seconds to check a prompt and blocks
# one carrying the word BLOCKME. On Enter after a paste it clears the
# composer, runs the session's own UserPromptSubmit hook from the
# --settings file the manager generated, and shows the check running. A
# blocked paste then goes back into the composer under the hook's block
# message and nothing more fires, the way Claude Code does. A passed one
# runs the Stop hook and shows the reply. Ctrl+C clears the composer.
# usage: sh fake-claude.sh FRAMES DELAY --settings FILE
frames=$1 delay=$2
shift 2
while [ $# -gt 0 ]; do
	[ "$1" = --settings ] && settings=$2
	shift
done
# Runs the first command the settings file holds for an event, as Claude
# Code runs it: through sh, with the session's environment.
hook() {
	command=$(awk -v event="\"$1\":" '$1 == event { found = 1 } found && /"command":/ { sub(/^[^:]*: "/, ""); sub(/"$/, ""); print; exit }' "$settings" |
		sed -e 's/\\u003e/>/g' -e 's/\\"/"/g')
	sh -c "$command" </dev/null
}
row=$(grep -n '❯' "$frames/empty.txt" | tail -n 1 | cut -d: -f1)
# A frame reaches the pane in one write, painted over the last, as a TUI
# draws: a screen blanked first and filled by a later process reads as an
# emptied composer in between.
cache=$(mktemp -d)
trap 'rm -rf "$cache"; exit' HUP INT TERM
trap 'rm -rf "$cache"' EXIT
show() {
	frame=$cache/$1-$2
	[ -f "$frame" ] || {
		printf '\033[H'
		awk 'NR > 1 { printf "\033[K\r\n" } { printf "%s", $0 } END { printf "\033[K\033[J" }' "$frames/$1.txt"
		printf '\033[%d;%dH' "$row" "$2"
	} >"$frame"
	cat "$frame"
}
stty raw -echo
printf '\033[?2004h'
hook SessionStart
show empty 3
pasted=0 cleared=empty
while :; do
	keys=$(dd bs=65536 count=1 2>/dev/null | od -An -v -c | tr -d ' \n')
	# tmux writes a paste a line at a time, so the word can arrive in an
	# earlier read than the closing bracket.
	case $keys in
	*200~*) blocks=0 ;;
	esac
	case $keys in
	*BLOCKME*) blocks=1 ;;
	esac
	# An Enter read together with the end of a paste submits it, as Claude
	# Code takes it.
	case $keys in
	*201~)
		pasted=1
		show pasted 28
		;;
	003)
		[ "$pasted" = 1 ] || continue
		pasted=0
		show "$cleared" 3
		;;
	'\r' | *'201~\r')
		case $keys in
		*201~*) pasted=1 ;;
		esac
		[ "$pasted" = 1 ] || continue
		show checking 3
		hook UserPromptSubmit
		sleep "$delay"
		if [ "$blocks" = 1 ]; then
			cleared=blocked-cleared
			show blocked 28
		else
			pasted=0
			hook Stop
			show replied 3
		fi
		;;
	esac
done
