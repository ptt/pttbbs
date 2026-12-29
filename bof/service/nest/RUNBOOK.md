# nest.svc 維護速查

以下都以 bbs 身分在 `$BBSHOME` 下執行，`<日期>` 是備份名稱裡的
`YYYYMMDD-HHMM`；細節見 [README.md](README.md)。

## 每日備份

設定都在 `etc/nest.svc.conf` 的 `[backup]`（範例見
`sample/etc/nest.svc.conf`），crontab 不用帶參數：

```ini
[backup]
# 或 cross = yes：shard N 備份到 shard N+1 的磁碟
dest = ~/backup/nest
# dest 下留幾份
keep = 14
# 哪天順便驗證：sun、1（每月 1 號）、1,15、always、never
verify = 1,15
log = ~/log/nest.backup.log
```

```
15 4 * * *  bin/nest.ctl daily-backup
```

看板的回收筒（板主按 `~`）就是 nest.svc 裡被刪除/移除的文章，不再寫進
`.timecap/`；放太久的用 cron 標記移出回收筒（鎖住的看板不動，資料仍保留在
storage，成功時沒有輸出）：

```
20 5 * * *  bin/nest.ctl archive-deleted -days 30
```

- 註解要自成一行（`nest.svc.conf` 不認行尾的 `#`）。
- 驗證的是本機的 checkpoint（複製完才驗），不讀回 `dest` 的那份（NFS 上很慢，
  複製視為不會出錯）；會整份讀過，所以只排在 `verify` 指定的日子。
- 每次執行會先鎖 `run/nest.backup.lock`，不會重複跑；輸出附加在 log，
  前後各有一行 `==== 時間 ...`，結尾是 `done` 或 `FAILED (exit N)`。
- 成功時沒有輸出；失敗時 stderr 印一行指向 log，cron 會寄信。
- log 只會一直變大，記得交給 rotatelog 輪替。
- 從舊的 wrapper script（`flock ... > log/...`）換過來：把 crontab 改成上面
  那行、刪掉 script；注意舊的鎖檔名不同，別讓新舊同時排在 crontab 裡。

看結果與處理：

- 最近幾次：`grep '^====' log/nest.backup.log | tail`；
  失敗的：`grep -B20 FAILED log/nest.backup.log | less`
- `another backup is running`：上一輪還沒跑完（或卡住）。
  `pgrep -fa 'nest.ctl daily-backup'` 看還在不在；在就等它，不在就是鎖
  已經放掉了，直接重跑。
- 手動跑、輸出直接看：`bin/nest.ctl daily-backup -log -`（其他 flag 也會
  蓋過設定檔，例如 `-verify`、`-dest DIR`；`-h` 會列出設定檔給的預設值）。
- `[backup]` 打錯字會直接報錯不備份（cron 會寄信），照訊息修正即可。
- 現在就驗一次最新的備份：
  `nest.svc -verify backup/nest/daily-<日期>`
- 做大動作前先手動備份：`nest.ctl backup before-xxx`（不會被自動清掉，
  用完記得刪）。

## 整個 db 壞掉：全部換成備份

1. 停 BBS 和會寫看板的 cron，`nest.ctl stop`（等到 nest.svc 真的結束才回來），確認
   `nest.ctl ping` 失敗。
2. `mv db/nest.db db/nest.db.broken`
3. `mkdir db/nest.db && cp -a backup/nest/daily-<日期>/. db/nest.db/`
   （多個 engine 時備份在 `backup/nest/shard-N/daily-<日期>`，每個 shard
   各自複製回去；不能留下舊的 `meta.sqlite3*`）
4. `bin/nest.svc`（不要用 `nest.ctl restart`，它等不了那麼久）。沒有
   `meta.sqlite3` 時它會自動從 Pebble 重建，`log/nest.svc.log` 每一百萬篇
   印一行進度，出現 `meta.sqlite3 rebuilt in` 才算好，再 `nest.ctl ping`。
5. `nest.ctl sync-dir --all --rebuild --dry-run` 看一下，再拿掉
   `--dry-run` 執行，把備份之後新發的文章從看板檔案補回來。
6. `nest.ctl render-community --all boards --jobs 8`，讓文章檔顯示
   nest.svc 現在的內容（舊文章的檔案還留著備份之後的推文）。
7. 開 BBS。備份之後在舊文章上的推文、投票、修改會遺失。

## 管理紀錄（modlog）與檢舉

nest.svc 也保存看板的管理紀錄、檢舉和禁言（`moderation.pebble`），
放在第一個 engine 的目錄，`backup`、`daily-backup` 會一起備份。看板裡的
`modlog.audit` 是管理紀錄的 cache；公開的 `modlog` 是板主可以編輯的檔案，
nest.svc 不會改寫它。

```
nest.ctl import-moderation --all        # 切換時匯入舊的 modlog.audit 和 reports（每板一次）
nest.ctl render-modlog <看板>           # modlog.audit 壞了或不見了：從資料庫重寫
nest.ctl reports <看板> -open           # 未處理的檢舉；- 是違反站規的
nest.ctl import-bans                    # 切換時匯入家目錄的 muted/b_*（全站一次）
nest.ctl bans <看板>                    # 禁言中的人；- 是全站
nest.ctl render-bans --all              # 家目錄的 muted/b_* 壞了或不見了：重寫
```

家目錄的 `muted/b_<看板>` 是禁言的 cache，mbbsd 和 bof 讀它來擋發文。

- nest.svc 停掉時寫的管理紀錄只會在看板檔案裡（`log/bof_storage.log`
  有記錄），不會進資料庫；這時不要 `render-modlog` 那些看板。
- 整個 db 放回備份時，管理紀錄和檢舉也一起回到備份那天；單一看板
  `restore-community` 不會動它們。

## 從備份取回（只看，不放回去）

- 列出備份裡的看板：`nest.ctl extract-backup -list backup/nest/daily-<日期>`
- 匯出一個板：
  `nest.ctl extract-backup -utf8 -o /tmp/Test Test backup/nest/daily-<日期>`
  （`-deleted` 連已刪的文章一起匯出；`index.jsonl` 有匿名文的真實作者，
  不要外流）
- 查壞資料（每篇一行 JSON，給 jq 用）：`nest.ctl dump -comments -votes [看板|#ID ...]`
  （nest.svc 執行中會先叫它做一份 checkpoint 來讀，讀完刪掉；被 `kill -9`
  的話要手動刪 `<data dir>/backup/dump-*`。讀備份用
  `-dir 'backup/nest/daily-<日期>'`。同樣有匿名文的真實作者，不要外流）

## 放回去

- 被刪除或移除的文章、推文（不需要備份）：`nest.ctl recover M.xxx@Test`、
  `nest.ctl recover-comment <post> <seq>`
- 被 purge 的單篇文章：用 `extract-backup` 取出，複製回
  `boards/T/Test/`，`nest.ctl recover M.xxx@Test`，再
  `nest.ctl sync-dir Test --add-missing`（會是新的 ID，沒有投票和編輯歷史）。
- 整個看板回到某天的樣子（ID、推文、投票、歷史都在）：
  ```
  nest.ctl lock-community Test restoring
  nest.ctl restore-community -dry-run Test backup/nest/daily-<日期>
  nest.ctl restore-community Test backup/nest/daily-<日期>
  nest.ctl unlock-community Test
  ```
  加 `-keep-newer` 會保留備份之後才有的文章。`.DIR` 和文章檔會自動重寫，
  不用再 `sync-dir` 或 `render-community`。這只還原文章；看板設定、
  看板裡的其他檔案要另外還原，精華區也要一起回到那天時，照
  `../gem/RUNBOOK.md` 先 `gem.ctl lock` 再放回、確認後 `gem.ctl unlock`
  （整套步驟見 [README.md](README.md) 的 "Restoring one board to a day"）。

## 鎖住看板

- `nest.ctl lock-community Test <原因>` 鎖住，`nest.ctl locks` 列出，
  `nest.ctl unlock-community Test` 解鎖。`-all` 是全部的看板（之後才建的不算）：
  `nest.ctl lock-community -all <原因>`、`nest.ctl unlock-community -all`（升級資料
  格式時用，見 [svc_upgrade.md](../../../docs/guide/svc_upgrade.md)）。
- 鎖住時只能讀，不能發文、推文、投票、修改、刪文；重開 nest.svc 也不會解鎖。

## 找文章與推文

- `nest.ctl search-posts` 可以組合看板、作者、時間、關鍵字、regexp：
  `-community Test -author SomeOne -since today -until 2026-11-30 關鍵字`
  （`-removed` 連已刪的一起找，`-ids` 只印 ID 給迴圈用）。
- `nest.ctl search-comments` 找推文，旗標相同，另加 `-history` 可一併搜尋
  `history.pebble` 中被編輯前的舊內容：
  `nest.ctl search-comments -days 7 -history 關鍵字`
  （舊站升級上線後，不指定 `-author` 的時間範圍查詢需先用
  `nest.ctl reindex-comments [-days N]` 線上補建時間索引）。
- 其他條件用 `nest.ctl sql "SELECT ..."`，唯讀，`c.community` 是看板表；
  本文和推文不在 SQL 裡。細節見 README 的 "Finding posts and comments"。

### 例：修好某人今天文章的一字雙色簽名檔

修正（pttbbs 84a290fca）之前 mbbsd 送文章給 nest.svc 時沒處理被色碼切開的雙位元字，
簽名檔裡的一字雙色變成 `?`。以修 SomeOne 今天的文章為例：

```
# 1. 找出文章（-removed 連已刪的也看）
nest.ctl search-posts -author SomeOne -since today
nest.ctl search-posts -author SomeOne -since today -ids > /tmp/someone.ids

# 2. 匯出本文：UTF-8 原樣留做備份，Big5 拿來改
mkdir -p /tmp/someone
for id in $(cat /tmp/someone.ids); do
  nest.ctl get-content $id /tmp/someone/$id.utf8
  nest.ctl get-content $id /tmp/someone/$id.big5 -big5
done

# 3. 對照他的簽名檔，把最後一個 "--" 行之後換成 sig.N 的前 6 行
#    （站簽、網址、編輯不在本文裡，不用管；舊文章先跑 split-site-sig）
#    （一字雙色照原本被切開的 Big5 寫法即可）
ls home/S/SomeOne/sig.*
vim -b /tmp/someone/<id>.big5

# 4. 寫回：-big5 會自動把一字雙色轉成 SGR 66
nest.ctl overwrite-content <id> /tmp/someone/<id>.big5 -big5
nest.ctl get-content <id> | cat -v | grep -n '\[66'
```

- `overwrite-content` 不留 revision、不記 modlog，看板檔案會自動重寫；
  不加 `-touch` 不會變成已修改。改壞了用備份放回：
  `nest.ctl overwrite-content <id> /tmp/someone/<id>.utf8`（不加 `-big5`）。
- 找全站可能壞掉的文章（`嗎?` 後面接色碼也會中，要人工看）：
  `nest.ctl search-posts -since <開 nest 的日期> -re '\?\x1b\[[0-9;]*m' -limit 10000`

## 大量修復文章（repair）

一次修很多篇（例如清掉舊損毀留下的 NUL，或自己寫程式修某種壞掉的格式）：

```
nest.ctl backup pre-repair
nest.ctl repair -n -community Test -strip-nul                  # 只算會改幾篇
nest.ctl repair -community Test,SYSOP -comments -strip-nul     # 推文也修
nest.ctl repair -match '某種壞掉的樣子' -filter "$BBSHOME/bin/fix.py"   # 自己寫的修法
```

- 跟 `overwrite-content` 一樣：不留 revision、不記 modlog，修改時間不變，看板檔案會重寫。
- 由 nest.svc 做，站照開；進度在 nest.svc 的 log。每篇寫回前會再讀一次，期間被編輯過的
  就跳過（`skipped=`）。
- 依序套用 `-strip-nul`、`-filter`；`-match` 只挑內文（Go regexp）符合的。內文是 UTF-8
  （一字雙色已是 SGR 66）。不給 `-community` 就是全站。
- filter 的寫法跟 gem 的一樣（`bof/service/gem/RUNBOOK.md` 的「自己寫 filter」，範例
  `bof/service/gem/examples/filter.py`），只是 `GEM_ENCODING` 是 `utf8`、回傳也要是 UTF-8；
  filter 由 nest.svc 執行。

### 作者名稱是 Big5（repair-names）

舊版 BoF 把系統發文者（`[Ptt警察局]`、`[馬路探子]` 等）的名字照 .DIR 的 Big5 送進
nest.svc，Lemmy API 就顯示成亂碼（U+FFFD），person 表也多出一份 Big5 名字的人。
更新 BoF（mbbsd、gateway）之後跑一次：

```
nest.ctl repair-names -n          # 只算有幾筆
nest.ctl repair-names             # 文章、轉錄、person
nest.ctl repair-names -comments   # 連推文也掃（要讀整個 comments.pebble，很慢）
```

- 不是 UTF-8 的名字當 Big5-UAO 轉成 UTF-8：meta.sqlite3 與 Pebble 的紀錄（文章、
  轉錄、轉錄來源；`-comments` 加上推文與推文作者索引）都改。Big5 名字的 person 刪掉，
  顯示時再以 UTF-8 名字登記（person.svc 裡舊的 Big5 legacy person 留著不用）。
- 由 nest.svc 做，站照開，可重跑；進度在 nest.svc 的 log。文章由 meta.sqlite3 找，
  約 4,900 萬篇讀一遍不到一分鐘。新版 nest.svc 收到的名字也會先這樣轉。

## 站簽（發信站、文章網址、編輯）

站簽存在 posts.pebble 裡文章的 meta（不在 meta.sqlite3，備份和 rebuild 都
不會掉），顯示時才接在本文的 `--` 後面，所以重新編輯（和 `get-content`）只看得到
本文和簽名檔。發文時的發信站、網址原樣存在 `BBSSiteSig`，最後一次「※ 編輯」
另外存在 `BBSEditMark`，每次編輯直接換掉。升級前就有的文章（和 import 進來的舊文章）站簽還在本文裡，要拆出來：

```
nest.ctl backup before-site-sig
nest.ctl split-site-sig --all --dry-run
nest.ctl split-site-sig --all            # 或指定看板：split-site-sig Test Gossiping
```

- 可以邊開站邊跑，跑過的文章不會再動；`--` 後面有推文之類的就留在本文裡。
- 文章看起來不變；只有好幾行「※ 編輯」的（只留最後一行）和之前在 nest 上
  編輯過的會重新 render。之前跑過的再跑一次，會把站簽裡的編輯行拆出來。

## 常見狀況

- `meta.sqlite3` 壞了：停 nest.svc，刪掉 `meta.sqlite3*`，再啟動（會自動重建）。
- 分數或推文數不對：停 nest.svc，`bin/nest.svc -recount`，再
  `nest.ctl sync-dir --all`。
- 當機或斷電後：`nest.svc -verify -quick db/nest.db`，再啟動。
- 磁碟滿了：調低 `-keep-local`，或刪掉 `db/nest.db/backup/` 裡舊的 checkpoint。
- 不要直接 `tar`/`rsync` 正在使用中的 db，也不要對同一個 `BBSHOME` 開第二個
  nest.svc。
