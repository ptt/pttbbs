#!/bin/sh
# Backs up a seventh of the boards and homes each day, by the first letter
# of their names, and the rest of the BBS on Sundays, into backup/ as
# <kind>.<letter>.new.tgz; those of the week before become *.tgz first.
#
# Usage: dailybackup.sh [weekday, 0-6]
set -u
cd "$(dirname "$0")/.." || exit 1

backup=backup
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
exit 0
