# mailbox.svc 維護速查

以下都以 bbs 身分在 `$BBSHOME` 下執行；`<id>` 是使用者帳號，`<M.file>` 是
`mailbox.ctl ls` / `mailbox.ctl trash` 列出的檔名，`<日期>` 是備份名稱裡的
`YYYYMMDD-HHMM`。細節見 [README.md](README.md)。站外信的收寄是 mailer.svc，見
[../mailer/RUNBOOK.md](../mailer/RUNBOOK.md)。

開了 `CONFIG_MAILBOX` 時，信箱以 mailbox.svc 的資料庫為準；`home/<c>/<id>/.DIR`
和 `M.*` 是它的 cache，只有 mailbox.svc 會寫（垃圾桶只在資料庫裡）。沒開時不用
跑 mailbox.svc，mbbsd 照舊直接寫檔案。

| 檔案 | 內容 |
|---|---|
| `etc/mailbox.svc.conf` | 設定（範例 `sample/etc/mailbox.svc.conf`）：mailbox.svc 的參數、`[backup]` |
| `run/mailbox.svc.sock` | mbbsd、`util/`、mailer.svc、`mailbox.ctl` 連這裡 |
| `db/mailbox.db/mailbox.pebble` | 資料庫 |
| `db/mailbox.db/backup/` | checkpoint |
| `log/mailbox.svc.log`、`log/mailbox.backup.log` | log |

## 啟動、重開、停止

- 啟動：`bin/mailbox.svc`（開了 `CONFIG_MAILBOX` 時 `bin/svc.ctl start-all` /
  `bin/shmctl init` 也會在 mailer.svc 之前啟動它），`mailbox.ctl ping` 確認。
- 改了 `mailbox.svc.conf` 的參數：`mailbox.ctl restart`。
- 停止：`mailbox.ctl stop`（等到 mailbox.svc 真的結束才回來）。
- 停掉的期間寄信、刪信、標記、回收筒都會失敗；讀信照常（讀 cache），但已讀不會
  記下。站外信 mailer.svc 會回暫時錯誤，MTA 之後重送。所以要儘快重開。

## 每日備份

設定在 `etc/mailbox.svc.conf` 的 `[backup]`，crontab 不用帶參數：

```ini
[backup]
dest = ~/backup/mailbox
keep = 14
keep_local = 2
verify = 1,15
log = ~/log/mailbox.backup.log
```

```
45 4 * * *  bin/mailbox.ctl daily-backup
```

- 跟 `gem.ctl daily-backup` 一樣：先在 `db/mailbox.db/backup/` 做 checkpoint，
  複製到 `dest`（跟上一份相同的 table 用 hard link），`verify` 指定的日子順便
  驗證本機的 checkpoint（不讀回 `dest`，NFS 上很慢），最後只清 `daily-*`。
- 每次執行會先鎖 `run/mailbox.backup.lock`；輸出附加在 log，前後各有一行
  `==== 時間 ...`，結尾是 `done` 或 `FAILED (exit N)`。成功時沒有輸出，失敗時
  stderr 印一行指向 log，cron 會寄信。
- 最近幾次：`grep '^====' log/mailbox.backup.log | tail`；
  失敗的：`grep -B20 FAILED log/mailbox.backup.log | less`。
- 手動跑、輸出直接看：`mailbox.ctl daily-backup -log -`（`-h` 列出設定檔給的
  預設值）。
- 現在就驗一次：`mailbox.ctl verify-backup backup/mailbox/daily-<日期>`（不用開
  mailbox.svc）。
- 做大動作前先手動備份：`mailbox.ctl backup before-xxx`（不會被自動清掉，用完
  記得刪）。
- `home/` 的備份照樣要做：cache 裡有每封信的內容和已讀狀態，資料庫壞掉時是最
  完整的來源（見下面）。

## 垃圾桶

- 使用者在信箱刪的信進垃圾桶，mbbsd 的資源回收筒（`~`）看的就是它，使用者可以
  自己放回。
- 站長：`mailbox.ctl trash <id>`（誰、何時刪的），
  `mailbox.ctl restore <id> <M.file>`。
- 定期清掉 30 天前刪的（cron 必加，不然會一直長大）：
  ```
  20 5 * * *  bin/mailbox.ctl purge -days 30
  ```
  鎖住的信箱這次會跳過。
- 馬上清掉一封：`mailbox.ctl purge <id> <M.file>`（不可逆）。

## 查一個信箱

```
mailbox.ctl stat <id>              # 信件數、未讀、大小、垃圾桶
mailbox.ctl ls <id>                # 跟 .DIR 同順序；+ 未讀、m 標記、r 已回、* 多人
mailbox.ctl cat <id> <M.file>      # 跟家目錄的檔案一樣（Big5）；-utf8 看資料庫裡的 UTF-8
mailbox.ctl mailboxes | wc -l      # 資料庫裡有幾個信箱
```

標題在 UTF-8 locale 下會轉成 UTF-8；`mailbox.ctl -encoding big5 ls <id>` 照原樣印。

## 鎖住信箱

- `mailbox.ctl lock <id> <原因>` 鎖住，`mailbox.ctl locks` 列出，
  `mailbox.ctl unlock <id>` 解鎖。`-all` 是全部的信箱（`locks` 列出時顯示成 `*`；升級資料格式時用，見
  [svc_upgrade.md](../../../docs/guide/svc_upgrade.md)）。
- 鎖住時能讀，但不能寄進來、刪、標記、放回；mbbsd 的操作會失敗，站外信 MTA
  之後重送。`import`、`render`、`verify`、`backup` 照常可用。重開 mailbox.svc
  也不會解鎖。
- `mailbox.ctl import-all` 會自己鎖全部、做完解開；被 `kill -9` 的話鎖會留
  著，`mailbox.ctl locks` 看到 `* ... import-all` 就手動 `unlock -all`。

## .DIR 跟資料庫對不起來

使用者說信箱列表怪怪的、信打不開、刪不掉（`couldnt_find_private_message`）：

1. `mailbox.ctl ls <id>` 看資料庫裡有什麼，跟 `home/<c>/<id>/.DIR` 比。
2. 資料庫是對的：`mailbox.ctl render <id>`，照資料庫重寫 `.DIR`，並補回不見的
   `M.*`。
3. 資料庫少了信，但 cache 檔案還在：
   ```
   mailbox.ctl backup before-<id>
   mailbox.ctl trash <id>                # 先看垃圾桶，-replace 會把它清掉
   mailbox.ctl lock <id> reimport
   mailbox.ctl import -replace <id>      # 照 .DIR 和 M.* 重新匯入
   mailbox.ctl unlock <id>
   ```
   重新匯入的信會拿到新的 ID，`.DIR` 裡列了但檔案不見的信會被拿掉。

## 檢查資料庫

- `mailbox.ctl verify`：檢查 key、reference count、內容大小，以及已經刪掉的帳號
  留下的信箱（刪帳號時 drop 失敗）；有問題就印出來並回傳 1。
- 有錯：先 `mailbox.ctl backup`，再 `mailbox.ctl verify -fix`（修 key 和
  reference count，丟掉刪掉的帳號留下的信箱；內容不見的信只會列出來，照上面用 `import -replace` 處理那個
  信箱）。`-fix` 執行時會擋住所有寫入，挑離峰時間跑。
- 當機或斷電後：啟動 mailbox.svc，再 `mailbox.ctl verify`。

## 整個資料庫壞掉

> [!WARNING]
> `mail_files = false` 之後 cache 只剩 `.DIR`，信件內容只在資料庫裡，**不能再從
> cache 匯入**，只能放回備份（見下面「cache 也壞了」）。

cache 裡有所有信（不含垃圾桶），所以通常**從 cache 重新匯入**比放回備份好：
備份之後收到的信不會掉，只有垃圾桶沒了，信也會拿到新的 ID。

1. 停站、停會寄信的 cron（`angel`、`lottery` 之類）。
2. `mailbox.ctl stop`，確認 `mailbox.ctl ping` 失敗。
3. `mv db/mailbox.db/mailbox.pebble db/mailbox.db/mailbox.pebble.broken`
4. `bin/mailbox.svc`，再 `mailbox.ctl import-all -j 8`（它會鎖住全部信箱，站外
   信這段期間會晚點到），然後 `mailbox.ctl verify`。結尾的 `failed` 不是 0 時，
   對那幾個帳號 `mailbox.ctl import -replace <id>`。
5. 開站、開 cron。

cache 也壞了（例如 `home/` 整個不見）才用備份：

- 先把 `home/` 從備份放回，再照上面從 cache 匯入；或
- 停 mailbox.svc，`cp -a backup/mailbox/daily-<日期> db/mailbox.db/mailbox.pebble`，
  啟動後 `mailbox.ctl render -all`。這樣會遺失備份之後收到的信（檔案還在，但
  不在 `.DIR` 裡）。

只要找回某人的幾封信（例如誤刪又清了垃圾桶）就不用整個放回：
`extract-backup` 直接唯讀讀備份，不用開 mailbox.svc，把一個信箱寫成 home 裡
的樣子（`.DIR`、`M.*`），輸出目錄要是新的或空的：

```
mailbox.ctl extract-backup -list <id> backup/mailbox/daily-<日期>    # 有幾個信箱、幾封信
mailbox.ctl extract-backup -o /tmp/restore/<id> <id> backup/mailbox/daily-<日期>
mailbox.ctl extract-backup -trash -o /tmp/restore/<id>.trash <id> backup/mailbox/daily-<日期>
```

同一個 id 砍掉重註冊過的話，`-list` 會列出好幾個（`published` 是當時帳號的
firstlogin），預設取最後一個，要別的用 `-published N`。

## 第一次開 CONFIG_MAILBOX

步驟見 `UPDATING.md` 的 "mailbox"。`import-all` 會自己鎖住全部信箱，中斷了可以
直接重跑，已匯入的信箱會跳過；還是要停掉會寄信的 cron。

### 不停站轉換（大站）

匯入要很久（ptt1 約 15 小時）時，不必停站：

1. 舊站照常跑（還沒開 `CONFIG_MAILBOX`），啟動 mailbox.svc，`mailbox.ctl
   import-all -j 8`。匯入不寫 `.DIR`，舊的 mbbsd 照常寫檔案；每個信箱記下匯入
   當時 `.DIR` 的時間和大小。
2. `etc/mailbox.svc.conf` 加上 `import_on_use = true`，`mailbox.ctl restart`。
3. 換上開了 `CONFIG_MAILBOX` 的 mbbsd（和 mailer.svc），重開站。`import-all`
   不必跑完：先中斷它（`mailbox.ctl locks` 看到 `* ... import-all` 就
   `unlock -all`，否則 mailbox.svc 會拒絕所有寫入），沒匯入到的交給下面兩步。
4. 每個信箱第一次被用到（上站讀信、收到信、`BBS_STAT_MAILBOX`……）時，
   mailbox.svc 先確認它（`BBS_ENSURE_MAILBOX`）：匯入之後 `.DIR` 變過就從檔案
   重新匯入，從沒匯入過的（`import_on_use`）就匯入，之後只由 mailbox.svc 寫。
   一般信箱只多幾十毫秒。
5. 背景把沒被用到的也做完：`mailbox.ctl import-all -changed -j 8`（不鎖信箱）。
   做完可以拿掉 `import_on_use`。
6. 之後才照 UPDATING.md 設 `mail_files = false`、`prune-files -all`。

`.DIR` 沒變只改了信件內容（很少見）不會被發現。轉換前已在資料庫垃圾桶裡的信，
重新匯入時會不見。

退回去只要拿掉 `CONFIG_MAILBOX` 重新編譯：這段期間的信都在 cache 裡，垃圾桶的
信不會回來。

## 帳號

mbbsd 刪帳號、改帳號、救回帳號時會跟著刪掉、改名、重新匯入信箱。刪帳號時信箱
會隨家目錄搬到 `tmp/<id>`，mailbox.svc 裡的那份（含垃圾桶）就刪了。中途失敗時
手動補：`mailbox.ctl rename <舊> <新>`、`mailbox.ctl drop <id>`、
`mailbox.ctl import <id>`（都只動資料庫，家目錄要另外處理）。

## 常見狀況

- `another instance is running`：已經有 mailbox.svc，或上次沒關乾淨。
  `pgrep -fa mailbox.svc` 看還在不在；不在就再啟動一次（它會清掉舊的 socket）。
- mbbsd 寄信、刪信全部失敗：`mailbox.ctl ping`；有回應就看 `mailbox.ctl locks`
  是不是有 `*` 沒解開。
- 磁碟滿了：調低 `keep_local`，或刪掉 `db/mailbox.db/backup/` 裡舊的
  checkpoint，確認 purge 的 cron 有在跑。
- 不要直接 `tar`/`rsync` 正在用的 `mailbox.pebble`，也不要對同一個 `BBSHOME`
  開第二個 mailbox.svc，也不要手動改 `.DIR`、`M.*`（會被 `render` 蓋掉，或跟
  資料庫對不起來）。
