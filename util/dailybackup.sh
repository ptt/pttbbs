#!/bin/sh
# Backs up a seventh of the boards and homes each day, by the first letter
# of their names, and the rest of the BBS on Sundays, into backup/ as
# <kind>.<letter>.new.tgz; those of the week before become *.tgz first.
#
# It also archives the backups of the services (<svc>.ctl daily-backup) for
# longer than their daily-* are kept: each backup/<svc>/ with a latest (or
# shard-N/latest for nest with several engines, which must agree) is tarred
# into backup/archive/<svc>-YYYYMMDD-HHMM.tar.zst, by the name of the backup it
# points at, once that is archive_months months (by month) after the last
# archive; kept for good. Unlike the hard-linked copies, they share no file
# with backup/<svc>/, so a file deleted or broken there spares them. No lock
# is taken, as daily-backup fails on a held one; latest is pruned only with
# keep = 1.
#
# Usage: dailybackup.sh [weekday, 0-6]
set -u
cd "$(dirname "$0")/.." || exit 1

backup=backup
archive=$backup/archive    # never inside a backup/<svc>/
archive_months=1           # months between the archives of a service
week=${1:-$(date +%w)}
case $week in
0) letters="A B C D E F G H" ;;
1) letters="I J K L M N O P" ;;
2) letters="Q R S T U V W X" ;;
3) letters="Y Z a b c d e" ;;
4) letters="f g h i j k l" ;;
5) letters="m n o p q r s" ;;
6) letters="t u v w x y z" ;;
*) echo "usage: $0 [0-6]" >&2; exit 1 ;;
esac

run() {
    echo "$*"
    nice -n 19 "$@"
}

mkdir -p "$backup" || exit 1
for f in "$backup"/*.new.tgz; do
    [ -e "$f" ] && mv "$f" "${f%.new.tgz}.tgz"
done

for c in $letters; do
    [ -d "home/$c" ] && run tar zcfh "$backup/home.$c.new.tgz" "home/$c"
    [ -d "boards/$c" ] && run tar zcf "$backup/board.$c.new.tgz" "boards/$c"
done

if [ "$week" = 0 ]; then
    set --
    for f in .BRD .PASSWDS .act .note .polling .post .post.old adm bin cron \
             etc log note.ans note.dat pttbbs register.log ussong; do
        [ -e "$f" ] && set -- "$@" "$f"
    done
    run tar zcf "$backup/general.new.tgz" "$@"
fi

# The archives of the services.
rc=0
if command -v zstd >/dev/null 2>&1; then
    ext=tar.zst; compress="zstd -q -T0"
else
    ext=tar.gz; compress=gzip
fi

# months <YYYYMMDD>: the months since year 0, to compare dates by month.
months() {
    echo $(( ${1%????} * 12 + $(echo "$1" | cut -c5-6 | sed 's/^0//') ))
}

# latest_of <root>: the dirs to archive, relative to root; none if no latest.
latest_of() {
    if [ -L "$1/latest" ]; then
        readlink "$1/latest"
        return
    fi
    first=
    for l in "$1"/shard-*/latest; do
        [ -L "$l" ] || continue
        t=$(readlink "$l")
        [ -z "$first" ] && first=$t
        if [ "$t" != "$first" ]; then
            echo "$1: shards disagree on latest ($first, $t)" >&2
            return 1
        fi
        s=${l%/latest}
        echo "${s##*/}/$t"
    done
}

rm -f "$archive"/*.tmp-*    # left by an interrupted run
for root in "$backup"/*/; do
    root=${root%/}
    [ "$root" = "$archive" ] && continue
    list=$(latest_of "$root") || { rc=1; continue; }
    [ -n "$list" ] || continue
    svc=${root##*/}
    # YYYYMMDD-HHMM of daily-YYYYMMDD-HHMM; others get today before the name.
    name=$(echo "$list" | head -n 1)
    name=${name##*/}
    stamp=$(echo "$name" | sed -n 's/^daily-\([0-9]\{8\}-[0-9]\{4\}\)$/\1/p')
    [ -n "$stamp" ] || stamp=$(date +%Y%m%d)-$name
    day=${stamp%%-*}
    mkdir -p "$archive" || exit 1
    last=$(ls -1 "$archive" | sed -n "s/^$svc-\([0-9]\{8\}\)-.*\.tar\.[a-z]*$/\1/p" | sort | tail -n 1)
    if [ -n "$last" ] && [ $(($(months "$day") - $(months "$last"))) -lt "$archive_months" ]; then
        continue
    fi
    out="$archive/$svc-$stamp.$ext"
    tmp="$out.tmp-$$"
    # shellcheck disable=SC2086
    if ! { run tar -I "$compress" -C "$root" -cf "$tmp" $list && mv "$tmp" "$out"; }; then
        echo "$root: archive failed" >&2
        rm -f "$tmp"
        rc=1
    fi
done
exit $rc
