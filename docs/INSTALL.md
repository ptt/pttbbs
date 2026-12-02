# 安裝 PttBBS

這份文件說明如何在 Debian、Ubuntu 與 FreeBSD 上從原始碼架一個新站。
升級既有的站請看 [UPDATING.md](../UPDATING.md)，日常維護見
[RUNBOOK.md](RUNBOOK.md)。

> [!WARNING]
> `main` 是批踢踢實業坊與批踢踢兔正在使用的開發版本，可能不穩定、有 bug，
> 或與舊版不相容。更新前請先看 [UPDATING.md](../UPDATING.md) 與 [PttCurrent 板](https://www.ptt.cc/bbs/PttCurrent/index.html)。

## 系統需求

- Debian 13（trixie）以上、Ubuntu 24.04 以上，或 FreeBSD 14 以上
- 一個一般帳號：自己的帳號就可以，也可以另開一個（例如 `bbs`）。
  不需要 root，也不需要特別的 shell。

以下都用這個帳號執行，並假設 BBS 的資料目錄（`BBSHOME`）就是它的家目錄 `~`。

## 安裝相依套件

Debian：

```sh
sudo apt install make gcc clang ccache git pkg-config python3 \
    libevent-dev golang-go
```

Ubuntu：同 Debian。Ubuntu 24.04 的 `golang-go` 太舊（需要 Go 1.23 以上），
請把它換成 `golang-1.23-go`，並把 `/usr/lib/go-1.23/bin` 加進 `PATH`。

FreeBSD（clang 已內建；以下的 `make` 請一律改用 `gmake`）：

```sh
sudo pkg install gmake ccache git pkgconf python3 libevent libiconv go
```

## 下載與設定

```sh
cd ~
git clone https://github.com/ptt/pttbbs
cd pttbbs
cp sample/pttbbs.conf pttbbs.conf
```

編輯 `pttbbs.conf`，至少確認以下幾項：

- `BBSUID`、`BBSGID`：填這個帳號的 `id -u` 與 `id -g`。
  以 root 啟動（例如 bind port 23）時，程式會切換成這個身分。
- `BBSHOME`：預設是編譯者的家目錄，通常不用設。要放別處時加上
  `#define BBSHOME "/srv/bbs"`（絕對路徑），以下的 `~` 都換成該目錄。
- 其餘設定：預設值是給大站用的，請依站台規模調整。

## 編譯與安裝

```sh
make -j$(nproc) all install            # FreeBSD: gmake -j$(sysctl -n hw.ncpu) all install
```

有裝 clang 與 ccache 時會自動使用。程式會裝到 `~/bin/`。

## 建立新站

> [!CAUTION]
> 這兩步只在第一次安裝時執行，已經有資料的站千萬不要跑。

```sh
make -C sample install                 # 複製預設的 etc/ 等檔案；改過 BBSHOME 時加上 BBSHOME=...
cd ~ && bin/initbbs -DoIt              # 建立看板、精華區等初始資料
```

精華區存在 gem.svc 裡，`initbbs` 會先把它啟動。從舊站搬來、已有 `man/` 的站請看
[service/gem/README.md](../service/gem/README.md)。

## 啟動與測試

```sh
cd ~
bin/shmctl init                        # 每次開機後執行一次：建立 shared memory、啟動各個 svc
bin/mbbsd -d -p 3000                   # -d 是 daemon mode；除錯時可先不加
telnet localhost 3000
```

註冊一個帳號，再把它設為站長，重新登入後生效：

```sh
bin/addadmin <您的帳號>                # 取消站長：bin/addadmin -r <帳號>
```

`shmctl init` 出現 `shmget error` 等錯誤時，多半是系統的 shared memory 上限不夠，
請看 [guide/FAQ.md](guide/FAQ.md)。

## 開機自動啟動

Debian / Ubuntu（systemd）：

```sh
sudo cp sample/pttbbs.service /etc/systemd/system/
sudoedit /etc/systemd/system/pttbbs.service   # 改 User、Group 與路徑
sudo systemctl daemon-reload
sudo systemctl enable --now pttbbs
```

這個 unit 以您的帳號執行，用 `CAP_NET_BIND_SERVICE` bind port 23，不需要 root。
停止時只關掉 listen 中的 mbbsd，已連線的使用者與各 svc 不受影響。

FreeBSD：參考 `sample/rc.local` 建立 `/etc/rc.local`（改掉裡面的帳號與路徑）。
它用 `bbsctl` 以 root bind port 23，要先照 [guide/tools.md](guide/tools.md)
安裝 `bbsctl`。

## 定期工作

```sh
crontab sample/crontab
```

`sample/crontab` 裡寫死了 `/home/bbs`，請換成您的 BBSHOME。

## 選用設定

**Port 23**：bind 1024 以下的 port 要 root 或 `CAP_NET_BIND_SERVICE`。除了上面的
systemd unit，也可以用 `bbsctl start`（見 [guide/tools.md](guide/tools.md)），
或以 root 執行 `bin/mbbsd -d -p 23`；以 root 啟動時，bind 完會切換成
`BBSUID`/`BBSGID`。

**logind**：大站可以讓 `daemon/logind` 接連線再交給 mbbsd。它不在預設的
`make all` 裡，請用 `make -C daemon/logind install` 安裝，設定見
`sample/etc/bindports_adv.conf`。

**tmpfs**：`~/tmp` 只放暫存檔，開站時由 `shmctl init` 清理，可以掛成 tmpfs
省下磁碟 I/O（要保留的東西放在 `purged/`）。在 `/etc/fstab` 加入下面一行
（換成您的路徑與帳號），再 `mount ~/tmp`：

```fstab
# Debian / Ubuntu
tmpfs  /home/bbs/tmp  tmpfs  rw,nosuid,nodev,noexec,noatime,size=2g,nr_inodes=1m,mode=0755,uid=bbs,gid=bbs  0 0
# FreeBSD
tmpfs  /home/bbs/tmp  tmpfs  rw,nosuid,noexec,size=2g,mode=0755,uid=bbs,gid=bbs  0  0
```

用 systemd 時，記得取消 `pttbbs.service` 裡 `RequiresMountsFor=` 的註解。

## 更新

```sh
cd ~/pttbbs
git pull
make -j$(nproc) all install
```

更新前請先看 [UPDATING.md](../UPDATING.md) 有沒有要手動處理的步驟。更多工具見
[guide/tools.md](guide/tools.md)。
