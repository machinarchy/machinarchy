# Machinarchy SSH fact collector. Read-only. It takes no argument and nothing
# from the controller: this text is the whole command. os-release is read as
# data, never sourced.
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
emit end ok
