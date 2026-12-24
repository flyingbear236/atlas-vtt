#!/usr/bin/env python3
import argparse
import hashlib
import shlex
import struct
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
DEFAULT_ARCHIVE = ROOT / '.tmp' / 'atlas-build' / 'atlas-portable-linux-x86_64.tar.gz'
BINARY_MEMBER = 'atlas/bin/atlas'
ELF_MACHINES = {62: 'x86_64', 183: 'aarch64'}

# These are the paths and the HTTP address used by the existing Atlas service.
REMOTE = r'''
set -eu
umask 077
expected=$1
service=atlas.service
binary=/opt/atlas/bin/atlas
data=/var/lib/atlas
gate="$data/.atlas-deploy-pending"
url=http://127.0.0.1:8080/
lock=/run/lock/atlas-deploy.lock

# A disconnected SSH client must not interrupt rollback with SIGPIPE.
log() {
    (printf '%s\n' "$*") || :
}

fail() {
    log "$*" >&2
    exit 1
}

check_binary() {
    printf '%s  %s\n' "${2:-$expected}" "$1" | sha256sum --check --status -
}

[ "$(id -u)" -eq 0 ] || fail 'Для выкладки нужен вход по SSH от root.'
'''

STATUS = REMOTE + r'''
# Open the lock only for the probe, never across systemctl or curl.
if [ ! -e "$lock" ] || flock -sn -E 42 9 9<"$lock"; then
    printf '%s\n' 'Блокировка выкладки свободна.'
elif [ "$?" -eq 42 ]; then
    printf '%s\n' 'Блокировка занята. Дождитесь окончания выкладки или отката.'
else
    fail 'Не удалось проверить блокировку выкладки.'
fi
systemctl show "$service" -p ActiveState -p SubState -p MainPID -p NRestarts -p Result
pid=$(systemctl show "$service" -p MainPID --value)
if [ "$pid" -gt 0 ] && [ -n "$expected" ]; then
    if check_binary "/proc/$pid/exe"; then
        printf '%s\n' 'Запущен бинарник из локального архива.'
    else
        printf '%s\n' 'Не удалось подтвердить совпадение запущенного бинарника с архивом.'
    fi
fi
if [ -e "$gate" ]; then
    printf '%s\n' 'Маркер .atlas-deploy-pending установлен. Доступ пока закрыт.'
    path=_atlas/ready
else
    printf '%s\n' 'Маркер .atlas-deploy-pending отсутствует.'
    path=
fi
if code=$(curl -sS --max-time 2 -o /dev/null -w '%{http_code}' "$url$path"); then
    printf '/%s HTTP %s\n' "$path" "$code"
else
    printf '/%s нет ответа от Atlas.\n' "$path"
fi
'''

UPDATE = REMOTE + r'''
backup_root=/var/backups/atlas
exec 9>"$lock"
flock -n 9 || fail 'На сервере уже выполняется выкладка или откат Atlas. Проверьте состояние с --status.'

valid_backup_name() {
    printf '%s\0' "$1" | LC_ALL=C grep -zExq '[0-9]{8}T[0-9]{6}Z(-[a-f0-9]{7,40})?\.[a-zA-Z0-9]{6}'
}

wait_for_atlas() (
    attempt=0
    while [ "$attempt" -lt 180 ]; do
        attempt=$((attempt + 1))
        if http_status=$(curl -fsS --max-time 2 -o /dev/null -w '%{http_code}' "$url${2:-}" 2>/dev/null) &&
           [ "$http_status" = "${3:-200}" ] && systemctl is-active --quiet "$service"; then
            running_pid=$(systemctl show "$service" -p MainPID --value)
            if check_binary "/proc/$running_pid/exe" "$1"; then
                return 0
            fi
        fi
        if [ "$attempt" -eq 1 ] || [ $((attempt % 15)) -eq 0 ]; then
            log "Ожидаю /${2:-} (HTTP ${3:-200}), попытка $attempt/180, ответ ${http_status:-000}."
        fi
        sleep 1
    done
    return 1
)

restore_pair() {
    systemctl stop "$service" &&
    [ -f "$gate" ] && [ ! -L "$gate" ] &&
    restore=$(mktemp -d /var/lib/.atlas-restore.XXXXXX) &&
    cp -a --reflink=auto "$backup/data" "$restore/data" &&
    cp -a "$backup/atlas" "$stage" || return 1
    if [ "$1" = keep ]; then
        cp -a "$binary" "$restore/atlas" || return 1
        log "Каталог для неудачной версии Atlas и её данных: $restore"
    fi
    mv -T "$data" "$restore/failed" || return 1
    if ! mv -T "$restore/data" "$data"; then
        mv -T "$restore/failed" "$data"
        return 1
    fi
    if ! mv -T "$stage" "$binary"; then
        mv -T "$data" "$restore/data" && mv -T "$restore/failed" "$data"
        return 1
    fi
}
'''

RECOVER = UPDATE + r'''
valid_backup_name "$2" || fail 'Укажите имя копии из сообщения о выкладке.'
backup="$backup_root/$2"
[ -d "$data" ] && [ ! -L "$data" ] && [ -f "$gate" ] && [ ! -L "$gate" ] ||
    fail 'Нет маркера незавершённой выкладки. Откат запрещён.'
[ -f "$binary" ] && [ ! -L "$binary" ] &&
    [ ! -L "$backup_root" ] && [ -d "$backup" ] && [ ! -L "$backup" ] &&
    [ -f "$backup/atlas" ] && [ -s "$backup/atlas" ] && [ -x "$backup/atlas" ] && [ ! -L "$backup/atlas" ] &&
    [ -d "$backup/data" ] && [ ! -L "$backup/data" ] &&
    [ ! -e "$backup/data/.atlas-deploy-pending" ] &&
    { [ -s "$backup/data/atlas.db" ] || [ -s "$backup/data/sessions.json" ]; } ||
    fail 'Не найдена полная резервная копия Atlas.'
# Older deployments created an empty marker. Only accept the most recent backup then.
if [ -s "$gate" ]; then
    [ "$(cat "$gate")" = "$2" ] || fail 'Копия не соответствует маркеру выкладки.'
else
    for candidate in "$backup_root"/*; do
        [ -d "$candidate" ] && valid_backup_name "${candidate##*/}" || continue
        [ ! "$candidate" -nt "$backup" ] || fail 'Есть более новая копия. Откат остановлен.'
    done
fi
previous=$(sha256sum "$backup/atlas")
stage=$(mktemp "$(dirname "$binary")/.atlas-deploy.XXXXXX")
trap 'rm -f -- "$stage"' EXIT
trap '' HUP INT TERM
log "Восстанавливаю Atlas из $backup"
restore_pair keep || fail "Не удалось восстановить Atlas. Проверьте $backup и ${restore:-$data}."
systemctl reset-failed "$service" || :
systemctl start "$service"
wait_for_atlas "${previous%% *}" || fail 'Прежний Atlas не прошёл проверку запуска. Проверьте журнал службы.'
log 'Прежний Atlas восстановлен, HTTP 200.'
'''

DEPLOY = UPDATE + r'''
architecture=$2

prune_backups() (
    export LC_ALL=C
    set --
    for candidate in "$backup_root"/*; do
        [ "$candidate" != "$backup" ] && [ -d "$candidate" ] && [ ! -L "$candidate" ] || continue
        [ -f "$candidate/atlas" ] && [ -s "$candidate/atlas" ] && [ -d "$candidate/data" ] || continue
        if valid_backup_name "${candidate##*/}"; then
            set -- "$@" "$candidate"
        fi
    done

    # Keep the backup just created and the two newest previous backups.
    while [ "$#" -gt 2 ]; do
        rm -rf --one-file-system --preserve-root=all -- "$1" || return 1
        printf 'Удалена старая резервная копия: %s\n' "$1"
        shift
    done
)

prune_backups_or_warn() {
    if ! prune_backups; then
        printf '%s\n' 'Не удалось очистить старые резервные копии.' >&2
    fi
}

[ "$(uname -m)" = "$architecture" ] || fail 'Архитектура архива не совпадает с сервером.'
systemctl is-active --quiet "$service" || fail 'Сервис atlas.service не запущен.'
pid=$(systemctl show "$service" -p MainPID --value)
[ "$(readlink "/proc/$pid/exe")" = "$binary" ] || fail 'Сервис запущен из другого бинарника.'
active_data=$(tr '\000' '\n' < "/proc/$pid/cmdline" | awk '
    /^--?data=/ { sub(/^--?data=/, ""); path=$0 }
    /^--?data$/ { getline; path=$0 }
    END { print path }
')
[ "$active_data" = "$data" ] && [ -d "$data" ] && [ ! -L "$data" ] ||
    fail 'Сервис использует другой каталог данных.'
[ ! -e "$gate" ] && [ ! -L "$gate" ] || fail 'Обнаружена незавершённая выкладка Atlas.'

stage=$(mktemp "$(dirname "$binary")/.atlas-deploy.XXXXXX")
pending_backup=
stopping=0
replaced=0
finish() {
    status=$?
    trap - EXIT
    trap '' HUP INT TERM
    set +e
    if [ "$status" -ne 0 ] && [ "$stopping" -eq 1 ]; then
        if [ "$replaced" -eq 1 ]; then
            [ -f "$gate" ] || { printf '%s\n' 'Доступ уже открыт, автоматический откат запрещён.' >&2; exit "$status"; }
            log 'Возвращаю прежний бинарник Atlas и его данные.' >&2
            if ! restore_pair discard; then
                printf 'Откат не удался. Резервная копия: %s\n' "$backup" >&2
                exit "$status"
            fi
            rm -rf --one-file-system --preserve-root=all -- "$restore"
        elif [ -f "$gate" ]; then
            rm -f -- "$gate"
        fi
        if ! systemctl start "$service"; then
            printf 'Прежний Atlas не запустился. Резервная копия: %s\n' "$backup" >&2
        elif [ -d "$backup/data" ]; then
            if previous=$(sha256sum "$backup/atlas") && wait_for_atlas "${previous%% *}"; then
                log 'Прежний Atlas восстановлен, HTTP 200.'
                prune_backups_or_warn
            else
                printf 'Прежний Atlas не прошёл проверку запуска. Резервная копия: %s\n' "$backup" >&2
            fi
        fi
    fi
    rm -f -- "$stage"
    if [ -n "$pending_backup" ]; then
        rm -rf --one-file-system --preserve-root=all -- "$pending_backup"
    fi
    exit "$status"
}
trap finish EXIT
trap 'exit 1' HUP INT TERM

cat > "$stage"
check_binary "$stage" || fail 'Контрольная сумма загруженного бинарника не совпала.'
if check_binary "$binary"; then
    printf '%s\n' 'Этот бинарник уже установлен.'
    exit 0
fi

[ ! -L "$backup_root" ] || fail 'Каталог резервных копий является символической ссылкой.'
install -d -m 0700 "$backup_root"
pending_backup=$(mktemp -d "$backup_root/.pending-$(date -u +%Y%m%dT%H%M%SZ).XXXXXX")
backup="$backup_root/${pending_backup##*/.pending-}"
cp -a "$binary" "$pending_backup/atlas"
chown --reference="$binary" "$stage"
chmod --reference="$binary" "$stage"

stopping=1
systemctl stop "$service"
cp -a --reflink=auto "$data" "$pending_backup/data"
mv -T -- "$pending_backup" "$backup"
pending_backup=
log "Резервная копия: $backup"
printf '%s\n' "${backup##*/}" > "$gate"
replaced=1
mv -T "$stage" "$binary"
log 'Запускаю Atlas с закрытым доступом и проверяю готовность.'
systemctl start "$service"

wait_for_atlas "$expected" _atlas/ready 204 || fail 'Atlas не прошёл проверку запуска.'
rm -- "$gate"
stopping=0
log 'Atlas готов. Проверяю главную страницу после открытия доступа.'
wait_for_atlas "$expected" || fail 'После открытия доступа Atlas не ответил на HTTP-запрос.'
log 'Atlas обновлён, HTTP 200.'
prune_backups_or_warn
'''


def extract_binary(archive_path, destination=None):
    with tarfile.open(archive_path, mode='r|gz') as archive:
        for member in archive:
            if member.name != BINARY_MEMBER:
                continue
            if not member.isfile():
                raise ValueError(f'{BINARY_MEMBER} должен быть обычным файлом')
            with archive.extractfile(member) as source:
                header = source.read(64)
                if len(header) != 64 or not header.startswith(b'\x7fELF\x02\x01\x01'):
                    raise ValueError(f'{BINARY_MEMBER} не является 64-битным ELF')
                architecture = ELF_MACHINES.get(struct.unpack_from('<H', header, 18)[0])
                if architecture is None:
                    raise ValueError('Неподдерживаемая архитектура бинарника')
                checksum = hashlib.sha256(header)
                if destination is not None:
                    destination.write(header)
                for chunk in iter(lambda: source.read(1024 * 1024), b''):
                    checksum.update(chunk)
                    if destination is not None:
                        destination.write(chunk)
                if destination is not None:
                    destination.seek(0)
                return architecture, checksum.hexdigest()
    raise ValueError(f'В архиве отсутствует {BINARY_MEMBER}')


def main():
    parser = argparse.ArgumentParser(description='Выложить готовый portable-архив Atlas по SSH.')
    parser.add_argument('server', help='SSH-адрес, например root@server')
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument('--status', action='store_true', help='проверить состояние Atlas без выкладки')
    mode.add_argument('--recover-pending', metavar='BACKUP', help='вернуть бинарник и данные из указанной копии при незавершённой выкладке')
    parser.add_argument('--archive', type=Path, default=DEFAULT_ARCHIVE, help='путь к готовому .tar.gz')
    parser.add_argument('--identity', type=Path, help='путь к приватному SSH-ключу')
    parser.add_argument('--port', type=int, help='порт SSH')
    args = parser.parse_args()

    ssh = [
        'ssh', '-T',
        '-o', 'ConnectTimeout=10',
        '-o', 'ServerAliveInterval=15',
        '-o', 'ServerAliveCountMax=3',
    ]
    if args.identity:
        ssh.extend(['-o', 'IdentitiesOnly=yes', '-i', str(args.identity.expanduser())])
    if args.port is not None:
        ssh.extend(['-p', str(args.port)])

    if args.recover_pending is not None:
        remote_command = shlex.join(['sh', '-c', RECOVER, 'atlas-recover', '', args.recover_pending])
        subprocess.run([*ssh, '--', args.server, remote_command], stdin=subprocess.DEVNULL, check=True)
        return

    archive_path = args.archive.expanduser().resolve()
    if args.status:
        checksum = ''
        try:
            _, checksum = extract_binary(archive_path)
        except (OSError, EOFError, ValueError, tarfile.TarError) as error:
            print(f'Проверка без сравнения с архивом: {error}', file=sys.stderr)
        remote_command = shlex.join(['sh', '-c', STATUS, 'atlas-status', checksum])
        subprocess.run([*ssh, '--', args.server, remote_command], stdin=subprocess.DEVNULL, check=True)
        return

    with tempfile.TemporaryFile() as binary:
        architecture, checksum = extract_binary(archive_path, binary)
        print(f'{archive_path} → {args.server} ({architecture})', flush=True)
        remote_command = shlex.join(['sh', '-c', DEPLOY, 'atlas-deploy', checksum, architecture])
        subprocess.run([*ssh, '--', args.server, remote_command], stdin=binary, check=True)


if __name__ == '__main__':
    try:
        main()
    except KeyboardInterrupt:
        sys.exit('SSH прерван. Выкладка или откат на сервере могут продолжаться. Проверьте состояние с --status.')
    except subprocess.CalledProcessError as error:
        sys.exit(f'Команда SSH завершилась ошибкой (код {error.returncode}).')
    except (OSError, EOFError, ValueError, tarfile.TarError) as error:
        sys.exit(f'Ошибка deploy-portable: {error}')
