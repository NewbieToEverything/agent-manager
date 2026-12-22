# Replays a tool's composer from frames captured with capture-pane -e, each
# with its caret where the tool left it (FRAMES/carets: frame, x, y). It
# starts on the frame START. A paste lands as the draft with the caret after
# it, and the Enter that follows submits it. Ctrl+U clears the composer.
# Each frame reaches the pane in one write with its caret, as a TUI writes
# a frame, so no capture reads a frame with the caret of the one before.
# usage: sh replay-composer.sh FRAMES START
frames=$1
drawn=$(mktemp)
trap 'rm -f "$drawn"' EXIT
show() {
	{
		printf '\033[2J\033[H'
		awk 'NR > 1 { printf "\r\n" } { printf "%s", $0 }' "$frames/$1.txt"
		printf '\033[%sH' "$(awk -v frame="$1" '$1 == frame { print $3 + 1 ";" $2 + 1 }' "$frames/carets")"
	} >"$drawn"
	cat "$drawn"
}
stty raw -echo
printf '\033[?2004h'
show "$2"
pasted=0
pasting=0
sequence='0 0 0 0 0 0'
while :; do
	keys=$(dd bs=65536 count=1 2>/dev/null | od -An -v -tu1)
	[ -n "$keys" ] || break
	for key in $keys; do
		sequence="${sequence#* } $key"
		case $sequence in
		'27 91 50 48 48 126')
			pasting=1
			;;
		'27 91 50 48 49 126')
			pasting=0
			pasted=1
			show composer-draft-end
			;;
		esac
		[ "$pasting" = 0 ] || continue
		case $key in
		13)
			[ "$pasted" = 1 ] || continue
			pasted=0
			show composer-empty
			;;
		21)
			pasted=0
			show composer-empty
			;;
		esac
	done
done
