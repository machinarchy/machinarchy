# Machinarchy SSH fact collector. Read-only. It takes no argument and nothing
# from the controller: this text is the whole command. os-release and custom
# fact files are read as data, never sourced or executed.
export LC_ALL=C
PATH=$PATH:/usr/bin:/bin
emit() {
	printf '@@MF1 %s %s\n' "$1" "$(printf %s "$2" | tr -d '\000-\037\177' | cut -c1-200)"
}
emit os "$(uname -s)"
emit kernel "$(uname -r)"
emit arch "$(uname -m)"
emit cpus "$(getconf _NPROCESSORS_ONLN 2>/dev/null || nproc 2>/dev/null)"
for f in /etc/os-release /usr/lib/os-release; do
	[ -r "$f" ] || continue
	while IFS= read -r line || [ -n "$line" ]; do
		case $line in
		PRETTY_NAME=*) emit name "${line#*=}" ;;
		VERSION_ID=*) emit version "${line#*=}" ;;
		esac
	done <"$f"
	break
done

# Custom facts (ADR-070): *.facts files of a root-owned directory. Only
# comments, blank lines and the size bounds are handled here; the controller
# reads each line.
custom_dir=/etc/machinarchy/facts.d
custom_uid=0
budget=12000
cut_off() { printf '@@MF1 custom_cut ok\n'; }
# trusted PATH TYPE: PATH is of that ls type (so not a symbolic link), owned by
# root and not writable by group or others. Sets size.
trusted() {
	info=$(ls -ldn "$1" 2>/dev/null) || return 1
	read -r mode _ uid _ size _ <<EOF
$info
EOF
	case $mode in
	"$2"????-??-*) [ "$uid" = "$custom_uid" ] ;;
	*) return 1 ;;
	esac
}
custom_facts() {
	[ -e "$custom_dir" ] || [ -h "$custom_dir" ] || return 0
	if ! trusted "$custom_dir" d || [ ! -r "$custom_dir" ] || [ ! -x "$custom_dir" ]; then
		cut_off
		return 0
	fi
	files=0
	for f in "$custom_dir"/.facts "$custom_dir"/.*.facts "$custom_dir"/*.facts; do
		[ -e "$f" ] || [ -h "$f" ] || continue
		files=$((files + 1))
		if [ "$files" -gt 16 ]; then
			cut_off
			return 0
		fi
		if ! trusted "$f" - || [ ! -r "$f" ] || [ "$size" -gt 8192 ]; then
			cut_off
			continue
		fi
		# A NUL becomes another control character, so its line is refused
		# rather than silently joined.
		while IFS= read -r line || [ -n "$line" ]; do
			rest=${line#"${line%%[![:space:]]*}"}
			case $rest in
			'' | '#'*) continue ;;
			esac
			if [ "${#line}" -gt 400 ]; then
				cut_off
				continue
			fi
			budget=$((budget - ${#line} - 14))
			if [ "$budget" -lt 0 ]; then
				cut_off
				return 0
			fi
			printf '@@MF1 custom %s\n' "$line"
		done <<EOF
$(head -c 8192 "$f" | tr '\000' '\001')
EOF
	done
}
custom_facts
emit end ok
