# A clean machine may already contain the downloaded Avion executable.
conflicts() {
    local root=${1:-/} path port sockets
    for path in etc/{postfix,dovecot,opendkim,opendkim.conf,rspamd,mysql,avion,avion-acme,exim4} \
        var/{lib/mysql,lib/rspamd,vmail,spool/postfix} etc/systemd/system/avion.service; do
        if [[ -e $root/$path || -L $root/$path ]]; then echo "/$path"; fi
    done
    if getent passwd vmail >/dev/null || getent group vmail >/dev/null; then echo "vmail account or group"; fi
    for port in 25 143 587 993 3306 8971 8891 11332 11333 11334; do
        sockets=$(ss -Hltn "sport = :$port") || return 1
        if [[ -n $sockets ]]; then echo "port $port is in use"; fi
    done
}
valid_host() {
    local label
    local -a labels
    [[ ${#1} -le 253 && $1 =~ ^[a-z0-9.-]+\.[a-z]{2,63}$ ]] || return 1
    IFS=. read -ra labels <<< "$1"
    for label in "${labels[@]}"; do
        [[ $label =~ ^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$ ]] || return 1
    done
}
