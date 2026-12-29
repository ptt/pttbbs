# 管理工具

## bbsctl

bbsctl 是一個很特別的程式，安裝有點複雜：

1. 先用跑 BBS 的帳號在 `util/` 下 `make bbsctl`
2. 改成 root 的權限在 `util/` 下 `make installbbsctl`

如此會把 bbsctl 安裝到 `$(BBSHOME)/bin/bbsctl` 下。
我們會建議您將 bbsctl 所在目錄加進您的 path 裡面，
或是建立 symbolic link 把 bbsctl 放到一個有設 path 的目錄
（像是 `/usr/local/bin` 將是一個符合 FreeBSD 程式置放路徑的目錄）。
您可以用 `ln -s $(BBSHOME)/bin/bbsctl /usr/local/bin/bbsctl`
（其中 `$(BBSHOME)` 請用您所設的 bbs 路徑代替，如 `/home/bbs`），
如此您將可以在任何一個目錄下使用 bbsctl。

> [!WARNING]
> bbsctl 是有 root setuid 的，這可能會有安全上的問題！

bbsctl 只有 root、跑 BBS 的帳號（`pttbbs.conf` 的 BBSUID）
以及加入 bbsadm 這個 group 的人才能使用
（關於如何設定 group 請見 [FAQ](FAQ.md)）。

您可以直接打 `bbsctl` 來看有什麼功能。主要的功能說明如下：

1. `bbsctl start`：啟動 mbbsd 或 logind（須先跑 `shmctl init`）。
   有 `etc/bindports.conf` 時照它的 `bbsctl mode`（`mbbsd`、`logind` 或 `multi`）
   和裡面列的 port 啟動，範例見 `sample/etc/bindports*.conf`；
   沒有的話用 mbbsd 聽 23、443、3000-3010。
   以往因為要 bind port 23 須要 root 所以要手動 su，
   不過現在有 bbsctl with setuid，請直接使用 `bbsctl start`。
2. `bbsctl stop`：會將所有正在 listen 的 mbbsd、logind 都砍掉，已連線的使用者不受影響。
3. `bbsctl restart`：即 `bbsctl stop; bbsctl start`。
   主要是如果程式更新的話，可以透過這個來直接重跑。
4. `bbsctl bbsadm`：給另開了 bbsadm 帳號的站用，若該使用者有加入 bbsadm 群組，則同於直接 su 成 bbsadm（不須密碼）。
   如此您可以將某些有管理權限的使用者，透過 `/etc/group` 放進 bbsadm 的群組，
   讓她們在 login 後可以直接用 `bbsctl bbsadm` 來換成 bbsadm 的權限。
5. `bbsctl STOP`、`nonstopSTOP`：砍掉**所有** mbbsd（連已連線的使用者），
   `fakeSTOP` 只列出會砍哪些；`ipcrm` 清掉所有 msg、shm、sem；
   `test` 把目前目錄的 `mbbsd` 複製成 `testmbbsd`，以 BBSUID 在 port 9000 跑。

## shmctl

這隻程式主要是外部用來輔助 shared-memory 正常運作的，直接打 `shmctl` 會列出所有指令。

1. `shmctl init`：開機後第一次執行（或手動清除 shm 後）用。
   先清掉 `tmp/` 裡已結束的 process 留下的暫存目錄（`tmp/<pid>/`），再建好 SHM、載入 bcache，再呼叫 `bin/svc.ctl start-all` 依序啟動所有啟用的服務。
2. `shmctl reset`：不重建 shm，重設各 busystate，並重啟 utmp.svc：utmp.svc 每次啟動都重建
   utmp SHM（舊的標成 retired，還在線上的 session 按下一個鍵就結束），所以重啟 utmp.svc
   就是 utmp 的 reset。
   `shmctl rebuild_utmp`：從目前的連線重建 utmp 表，不踢人（轉給 `utmp.ctl rebuild`）。
3. utmp 相關的指令現在都交給 utmp.svc（`service/utmp`）：
   - `shmctl utmpfix` 即 `utmp.ctl fix`：清掉已經不存在的 process 留下的 utmp
     record，並修好壞掉的表格連結。**process 還活著就不會被清**，
     也不再踢 idle 的使用者；以前的 `-n`、`-t <秒>` 等參數已經沒有作用。
   - 不必再用 crontab 定時跑 utmpfix：在 `etc/utmp.svc.conf` 設 `fix-interval`
     （範例設 60s），utmp.svc 會自己定時做。
   - `shmctl utmpsortd` 改成啟動 utmp.svc（更新間隔設在 `etc/utmp.svc.conf` 的
     `interval`）；`utmpstatus`、`utmpreset`、`utmpwatch` 也都轉給 `utmp.ctl`。
     沒有 `bin/utmp.ctl` 時，`utmpfix` 會直接失敗。
4. 其他：`reloadbcache`、`fixbcache`、`reloadfcache`、`reloadpttcache` 重新載入或修好
   各種 cache；`listpid`、`listbrd`、`hotboard`、`usermode`、`showstat` 看 shm 裡的
   資料；`showglobal`、`setglobal` 看或改 `GLOBALVAR[]`。

## svc.ctl

一次管理所有 BBS 服務（`person` 最先、`bof` 最後，並依編譯時的 `pttbbs.conf` 決定哪些服務啟用）：

- `bin/svc.ctl start-all`：依序啟動所有啟用的服務並確認都能回應 `ping`（已在跑的不重啟）。
- `bin/svc.ctl stop-all`：以反向順序停止所有執行中的服務（包含未啟用但仍在跑的）。
- `bin/svc.ctl restart-all`：先 `stop-all`，全部停掉後再 `start-all`（有服務停不下來時中止）。
- `bin/svc.ctl ping-all`：檢查每個服務是否回應 `ping`（附 pid）。
- 共用參數：`-bbshome <dir>`、`-timeout <D>`。

## person.ctl enable-sysop

`bin/person.ctl enable-sysop <帳號>` 把一個帳號設為站長（站長、看板、帳號、聊天室總管等權限），
`bin/person.ctl enable-sysop -r <帳號>` 取消。對方重新登入後生效。新站註冊好第一個帳號後用它開站長；
`SYSOP` 保留給系統信件，不能註冊也不能登入。

## Makefile 參數

這些參數定義在最上層的 `pttbbs.mk`，所有用它的 Makefile 都適用：

1. `make all`：一般的編譯，用 `OPTFLAGS` 的最佳化參數並加上 `-g`。
2. `make DEBUG=1`：一般用來 debug 的情況下會用到，會定義 `DEBUG` 開啟一些 DEBUG 的程式碼，
   並改用 `-g -O0` 編譯（同 `GDB=1`），以方便用 gdb 來 attach。
3. `make NO_FORK=1`：定義 `NO_FORK`，這通常都是很特別的情況才會用到。
4. `make PROFILING=1`：加上 `-pg` 做 profiling（同時開 `NO_FORK`）。
