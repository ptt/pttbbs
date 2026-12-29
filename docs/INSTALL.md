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

```sh
make -C sample install                 # 複製預設的 etc/ 等檔案；改過 BBSHOME 時加上 BBSHOME=...
cd ~ && bin/initbbs -DoIt              # 建立看板、精華區等初始資料
```

> [!CAUTION]
> `initbbs` 只在第一次安裝時執行，已經有資料的站千萬不要跑。`make -C sample install` 只補站上沒有的
> 檔案，不會蓋掉已有的，更新時也可以跑。

精華區存在 gem.svc 裡，`initbbs` 會先把它啟動。從舊站搬來、已有 `man/` 的站請看
[bof/service/gem/README.md](../bof/service/gem/README.md)。

## 啟動與測試

```sh
cd ~
bin/shmctl init                        # 每次開機後執行一次：建立 shared memory，並透過 bin/svc.ctl start-all 啟動各個 svc
bin/svc.ctl ping-all                   # 檢查所有服務狀態（另提供 stop-all、restart-all）
bin/mbbsd -d -p 3000                   # -d 是 daemon mode；除錯時可先不加
telnet localhost 3000
```

註冊一個帳號，再把它設為站長，重新登入後生效：

```sh
bin/person.ctl enable-sysop <您的帳號> # 取消站長：bin/person.ctl enable-sysop -r <帳號>
```

`shmctl init` 出現 `[shm open error]`、`[shm ftruncate error]` 或 `[shm mmap error]`
等錯誤時，請檢查下方的「Shared Memory」設定。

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

### Shared Memory（POSIX SHM 與大頁設定）

PttBBS 一律使用 POSIX SHM，共三份：主 SHM（`SHM_NAME`，約 8 MB）、utmp SHM
（`UTMP_SHM_NAME`，PTT 規模約 240 MB）與 person SHM（`PERSON_SHM_NAME`，200 萬
帳號約 160 MB；`person.svc` / `utmp.svc` 重啟重建期間新舊兩份會短暫共存）。

**預設模式（未定義 `CONFIG_HUGEPAGES`）**

- **Linux**：SHM 檔放在 `/dev/shm`（tmpfs）。預設大小為實體記憶體的 50%；若空間
  不夠或想讓 `MADV_HUGEPAGE` 啟用 transparent huge pages（THP），可在 `/etc/fstab`
  調整並重新掛載：

  ```fstab
  tmpfs  /dev/shm  tmpfs  defaults,size=2G,huge=advise  0  0
  ```

  ```sh
  sudo systemctl daemon-reload
  sudo mount -o remount /dev/shm
  ```

- **FreeBSD**：使用內建 POSIX SHM，搭配 `MAP_ALIGNED_SUPER` 與預設開啟的
  superpage promotion（`vm.pmap.pg_ps_enabled=1`）自動升格為 2 MB 頁，通常不需
  額外設定。

**強制 2 MB 大頁模式（在 `pttbbs.conf` 定義 `#define CONFIG_HUGEPAGES 1`）**

適合大量 `mbbsd` 同時連線的大站，可固定使用 2 MB 頁以減少 page table 記憶體與
TLB miss；拿不到大頁時不會退回一般頁，`shmctl init` 會直接失敗。

- **Linux（`hugetlbfs`）**：SHM 改放在 `/dev/hugepages`（可用 `HUGEPAGES_PATH`
  更改），需預留足夠的 2 MB 頁（`person.svc` 與 `utmp.svc` 重啟會原地重用既有 SHM，
  以 PTT 規模計算主 SHM + utmp + person 約 `4 + 113 + 78 = 195` 頁，建議留 `220` 頁
  以上；編譯時 `testsz` 會直接印出您站台設定所需的頁數）並讓 BBS 帳號可寫入掛載點：

  1. 預留 huge pages（寫進 `/etc/sysctl.d/99-pttbbs.conf` 開機自動套用）：

     ```ini
     vm.nr_hugepages = 220
     ```

     ```sh
     sudo sysctl --system
     grep HugePages_ /proc/meminfo   # 確認 HugePages_Total / HugePages_Free 達到預期
     ```

     > [!NOTE]
     > `vm.nr_hugepages` 雖可動態調整，但系統跑久了記憶體碎片化時，動態調大可能湊
     > 不滿目標頁數；建議開機即套用（或在 kernel boot 參數加上 `hugepages=220`）。

  2. 在 `/etc/fstab` 掛載 `hugetlbfs` 讓 BBS 帳號（下例為 `bbs`）可讀寫：

     ```fstab
     hugetlbfs  /dev/hugepages  hugetlbfs  rw,uid=bbs,gid=bbs,mode=0755,x-mount.mkdir  0  0
     ```

     ```sh
     sudo mkdir -p /dev/hugepages
     sudo systemctl daemon-reload
     sudo mount /dev/hugepages       # 已掛載則改用 sudo mount -o remount /dev/hugepages
     ```

- **FreeBSD 13+**：使用 `shm_create_largepage()` 建立 2 MB largepage POSIX SHM，
  不需掛載 `hugetlbfs`。

**檢視與清理 SHM**

- 清理時請先停站，再刪除 `/dev/shm/bbs_*`（開 `CONFIG_HUGEPAGES` 時改刪
  `/dev/hugepages/bbs_*`）；不再使用 SysV 的 `ipcrm`。
- 檢查哪些行程仍在使用特定 SHM（含已刪除但尚未 `munmap` 的舊份）：

  ```sh
  sudo lsof | grep '/dev/shm/bbs_'        # CONFIG_HUGEPAGES 時改查 /dev/hugepages/bbs_
  ```

## 更新

```sh
cd ~/pttbbs
git pull
make -j$(nproc) all install
```

更新前請先看 [UPDATING.md](../UPDATING.md) 有沒有要手動處理的步驟。更多工具見
[guide/tools.md](guide/tools.md)。
