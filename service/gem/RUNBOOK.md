# gem.svc 維護速查

以下都以 bbs 身分在 `$BBSHOME` 下執行，`<日期>` 是備份名稱裡的
`YYYYMMDD-HHMM`；細節見 [README.md](README.md) 的 "Backups and restores"。

## 每日備份

設定都在 `etc/gem.svc.conf` 的 `[backup]`（範例見
`sample/etc/gem.svc.conf`），crontab 不用帶參數：

```ini
[backup]
dest = ~/backup/gem
# dest 下留幾份
keep = 35
# 哪天順便驗證：sun、1（每月 1 號）、1,15、always、never
verify = sun
log = ~/log/gem.backup.log
```

```
30 4 * * *  bin/gem.ctl daily-backup
```

- 驗證的是本機的 checkpoint（複製完才驗），不讀回 `dest` 的那份（NFS 上很慢，
  複製視為不會出錯）；會整份讀過，所以只排在 `verify` 指定的日子。
- 每次執行會先鎖 `run/gem.backup.lock`，不會重複跑；輸出附加在 log，
  前後各有一行 `==== 時間 ...`，結尾是 `done` 或 `FAILED (exit N)`。
- 成功時沒有輸出；失敗時 stderr 印一行指向 log，cron 會寄信。
- log 只會一直變大，記得交給 rotatelog 輪替。
- 從舊的 wrapper script（`flock ... > log/...`）換過來：把 crontab 改成上面
  那行、刪掉 script；注意舊的鎖檔名不同，別讓新舊同時排在 crontab 裡。

看結果與處理：

- 最近幾次：`grep '^====' log/gem.backup.log | tail`；
  失敗的：`grep -B20 FAILED log/gem.backup.log | less`
- `another backup is running`：上一輪還沒跑完（或卡住）。
  `pgrep -fa 'gem.ctl daily-backup'` 看還在不在；在就等它，不在就是鎖
  已經放掉了，直接重跑。
- 手動跑、輸出直接看：`bin/gem.ctl daily-backup -log -`（其他 flag 也會
  蓋過設定檔，例如 `-verify`、`-dest DIR`；`-h` 會列出設定檔給的預設值）。
- `[backup]` 打錯字會直接報錯不備份（cron 會寄信），照訊息修正即可。
- 現在就驗一次最新的備份：`gem.ctl verify-backup backup/gem/daily-<日期>`
- 做大動作前先手動備份：`gem.ctl backup before-xxx`（不會被自動清掉）。

## 整個 db 壞掉：全部換成備份

1. `gem.ctl stop`（等到 gem.svc 真的結束才回來），確認 `gem.ctl ping` 失敗。
2. `cd db/gem.db && mkdir broken && mv gem.pebble contents.pebble broken/`
3. `cp -a $BBSHOME/backup/gem/daily-<日期>/index gem.pebble`、
   `cp -a $BBSHOME/backup/gem/daily-<日期>/contents contents.pebble`
4. `bin/gem.svc`，再 `gem.ctl verify`。備份之後的精華區變動全部遺失。

## 一字雙色轉成 SGR 66

匯入時檔案原樣保存，一字雙色仍是拆開的寫法。`convert` 把整個 db 複製成新的一份，
內容照 `upgrade/convert_sgr_66` 的規則改寫（仍是 Big5），共用的目錄照樣共用：

1. `gem.ctl stop`（或改轉備份，但備份之後的變動會遺失）。
2. `gem.ctl convert -sgr66 db/gem.db /home/bbs/gem.new`（結束時會自己 verify，
   要多一份 db 的空間）。
3. `cd db/gem.db && mkdir old && mv gem.pebble contents.pebble old/`，再把
   `/home/bbs/gem.new/` 下的 `gem.pebble`、`contents.pebble` 搬進來。
4. `bin/gem.svc`。有問題就停掉、把 `old/` 搬回來。

整站換 UTF-8（或換回 Big5）時用 `-to utf8`（`-to big5`），步驟一樣，標題也會轉；
換好 db 後 gem.svc、mbbsd 要用新編碼 build，否則 gem.svc 會拒絕開 db。輸出的
`cut` 是轉 UTF-8 後放不下而截短的標題，`lossy` 是轉 Big5 時 UAO 沒有、變成 `?` 的。

轉換預設保留內容裡的 NUL（舊硬碟損毀留下的整塊 0、色碼 ESC 變 0）。加
`-strip-nul`（可單獨用，或配 `-sgr66`、`-to`）會把文字檔裡的 NUL 去掉，二進位檔不動。

## 從備份取回（只看）

`extract-backup` 直接唯讀讀備份，不用開 gem.svc，寫出來的檔案跟 `export`
一樣（`.DIR`、`M.*`、`D*/`，Big5）：

```
gem.ctl extract-backup -list backup/gem/daily-<日期>                     # 備份裡有哪些精華區
gem.ctl extract-backup -o /tmp/restore/Test Test backup/gem/daily-<日期>
gem.ctl extract-backup -trash -o /tmp/restore/Test.trash Test backup/gem/daily-<日期>   # 當時的垃圾桶
```

輸出目錄要是新的或空的。

## 查壞資料

`gem.ctl dump` 把每個項目寫成一行 JSON（標題轉成 UTF-8），給 jq 或 script 用。
不加 `-backup` 時會請 gem.svc 做一個 checkpoint，讀完就刪，不碰線上資料：

```
gem.ctl dump > /tmp/gem.jsonl                                    # 全部
gem.ctl dump -trash -raw Test                                    # 一個區、連垃圾桶、原始 header
gem.ctl dump -backup backup/gem/daily-<日期> | jq -c 'select(.kind=="missing")'
```

中途被砍掉的話，`db/gem.db/backup/` 可能留下 `dump-*`，手動刪掉。

## 放回去

- 在 mbbsd 裡刪掉的（還在垃圾桶，預設 30 天）：`gem.ctl trash Test`、
  `gem.ctl restore Test T.<...>`
- 整個精華區換回備份那天：`gem.ctl import -replace -dir /tmp/restore/Test Test`
  （垃圾桶保留現在的）
- 只放回某個目錄或檔案：
  ```
  gem.ctl import -dir /tmp/restore/Test board:RestoreTmp
  gem.ctl cp RestoreTmp D1A2/D3B4 Test D1A2      # 名稱衝突時加 -name
  gem.ctl delete-root board:RestoreTmp
  ```
- 看板被刪過又重開：`gem.ctl import -replace -dir /tmp/restore/<舊板名> <板名>`

## 鎖住精華區

- `gem.ctl lock Test <原因>` 鎖住，`gem.ctl locks` 列出，`gem.ctl unlock Test` 解鎖。
- 鎖住時只能讀、匯出和 `import`，不能新增、修改、刪除、搬移；mbbsd 會顯示
  精華區維護中。重開 gem.svc 也不會解鎖。
- 放回備份內容前先鎖，確認沒問題再解鎖。

## 精華區連到 etc/ 的檔案（例如進站畫面）

以前站長在 Note 精華區改進站畫面，是靠 `man/` 裡指向 `etc/` 的 symlink；
匯入 gem.svc 後這些項目變成 missing。改成 gem.svc 的連結（link）後，
mbbsd 看到的是一般檔案，讀到和存檔寫入的都直接是 `etc/` 那個檔案，
不會有第二份。

mbbsd 會讀的畫面檔：

| 檔案 | 什麼時候顯示 |
|---|---|
| `etc/Welcome` | 連線後、輸入帳號前 |
| `etc/Welcome_login.0` ~ `.4` | 登入後隨機一張（`CONFIG_MULTI_WELCOME_LOGIN`；張數由每小時的 `bin/account` 數從 0 開始連續存在幾個） |
| `etc/Welcome_login` | 登入後（沒開 `CONFIG_MULTI_WELCOME_LOGIN` 時） |
| `etc/Logout` | 離站時 |
| `etc/goodbye` | 帳號密碼錯太多次時 |

步驟：

1. `etc/gem.svc.conf` 讓看板可以連到 `etc/`，再 `gem.ctl restart`：
   ```
   [board Note]
   links = etc/
   ```
2. 已經有項目（例如匯入後 missing 的）就直接改成連結：
   ```
   gem.ctl ls Note D2D4/D50D                       # 找 filename
   gem.ctl link Note D2D4/D50D/S3FE93553 '~/etc/Welcome_login.0'
   gem.ctl link Note D2D4/D50D/M.1200328849.A.B78 '~/etc/Welcome_login.1'
   ```
   沒有的話先建一個再連（內容會被連結取代，給空的就好）：
   ```
   gem.ctl add -name S.Welcome Note D2D4 "☆ 站前畫面" /dev/null
   gem.ctl link Note D2D4/S.Welcome '~/etc/Welcome'
   gem.ctl add -name S.Logout Note D2D4 "☆ 離站畫面" /dev/null
   gem.ctl link Note D2D4/S.Logout '~/etc/Logout'
   gem.ctl title Note D2D4/S.Logout "☆ 離站畫面 (etc/Logout)"   # 之後要改標題
   ```
3. 確認：
   ```
   gem.ctl ls Note D2D4/D50D                 # 好的連結顯示成 file（大小是 etc/ 檔案的大小）
   gem.ctl cat Note D2D4/D50D/S3FE93553 | head
   gem.ctl dump Note | jq -c 'select(.kind=="link") | {path, name, target}'
   ```
   目標裡的 `~` 代表 BBSHOME：`gem.ctl link` 寫 `~/etc/Welcome`，或在
   `$BBSHOME` 下寫 `etc/Welcome`（以執行 gem.ctl 的目錄為準）、絕對路徑都
   可以，記下來一律是 `~/etc/Welcome`，BBSHOME 搬家也不用改。`~` 要加引號，
   不然 shell 會先換成 `$HOME`（bbs 的 `$HOME` 就是 BBSHOME 時也沒關係）。
   匯入的 symlink 則照原樣保留。

注意：

- 目標寫 BBSHOME 底下的相對路徑（`etc/Welcome`），不能用絕對路徑或 `..`，
  而且要在看板 `links` 列出的開頭之下。
- **目標把 symlink 都解開後（`readlink -f`）必須還在 BBSHOME 的實體目錄
  裡**（BBSHOME 本身也會先解開），而且檔案要存在。例如 `etc/Welcome_login.0`
  是指到 `/shared/screens/...` 的 symlink，或 `etc/` 整個連到 BBSHOME 外面，
  `gem.ctl link` 就直接失敗（`bbs_gem_link_out_of_bbshome`，會印出解開後的
  路徑；檔案不在是 `bbs_gem_link_target_missing`）。把檔案放回 BBSHOME 裡
  （或讓 symlink 指在 BBSHOME 裡面）再連。
- 連好之後檔案才被移走或改成指到外面的，那個連結就失效：`gem.ctl ls` 顯示
  `link`、mbbsd 說「此項目已損毀」，`gem.ctl cat` 的錯誤會說原因；把檔案
  放回去就好，不用重做連結。
- 複製只複製當下的內容，不會把連結帶走；搬到不允許的看板就失效。
- `etc/` 的檔案不在 gem.svc 的備份裡，要另外備份。
- `resolve-links` 的 log 出現 `out of the gem areas; for external links,
  check the RUNBOOK.md`：那個 symlink 指到精華區外（例如 `etc/`）。要保留
  成連結，就在看板加 `links = <路徑開頭>` 再跑一次 `gem.ctl resolve-links`
  （已經變成 missing 的用 `gem.ctl link`）。
- 新增 `etc/Welcome_login.N` 後，要等 `bin/account`（每小時）重新數張數才
  會輪到它。

## 停不下來

`gem.ctl stop`（或 `pkill -TERM -x gem.svc`）後 gem.svc 會等跑到一半的命令做完、再關資料庫，
等待中每 5 秒在 log 寫一行在等什麼：

- `stopping: still waiting for 1 commands: VERIFY fix (2m10s)`：在等命令。
- `closing: still closing the contents (1 compactions of 300 MB) after 15s`：
  在等 Pebble 做完 compaction（無法中斷），通常再等一下就好。關閉時只 sync
  WAL、不 flush memtable，下次啟動由 WAL 補回。

再送一次 `TERM`：把所有 goroutine 的 stack 寫進 log（找它卡在哪）；送第三次：
直接結束，不關資料庫。Pebble 下次啟動會用 WAL 補回已寫入的資料，但跑到
一半的命令可能只做了一部分，之後跑一次 `gem.ctl verify`。

## 常見狀況

- `gem.ctl verify` 有錯：先 `gem.ctl backup`，再 `gem.ctl verify -fix`。
- 當機或斷電後：啟動 gem.svc，再 `gem.ctl verify`。
- 磁碟滿了：調低 `-keep-local`，或刪掉 `db/gem.db/backup/` 裡舊的 checkpoint。
- 不要直接 `tar`/`rsync` 正在使用中的 `gem.pebble`、`contents.pebble`。
