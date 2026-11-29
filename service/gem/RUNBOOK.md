# gem.svc 維護速查

以下都以 bbs 身分在 `$BBSHOME` 下執行，`<日期>` 是備份名稱裡的
`YYYYMMDD-HHMM`；細節見 [README.md](README.md) 的 "Backups and restores"。

## 每日備份

- crontab：週一到週六 `bin/gem.ctl daily-backup -dest backup/gem`，週日加
  `-verify`（會把備份整份讀過，放在 NFS 上很慢）。
- 現在就驗一次最新的備份：`gem.ctl verify-backup backup/gem/daily-<日期>`
- 做大動作前先手動備份：`gem.ctl backup before-xxx`（不會被自動清掉）。

## 整個 db 壞掉：全部換成備份

1. `pkill -TERM -x gem.svc`，確認 `gem.ctl ping` 失敗。
2. `cd db/gem.db && mkdir broken && mv gem.pebble contents.pebble broken/`
3. `cp -a $BBSHOME/backup/gem/daily-<日期>/index gem.pebble`、
   `cp -a $BBSHOME/backup/gem/daily-<日期>/contents contents.pebble`
4. `bin/gem.svc`，再 `gem.ctl verify`。備份之後的精華區變動全部遺失。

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

匯入前是指向 `etc/` 的 symlink、匯入後變成 missing 的項目，可以改成連結，
在 BBS 上看到和修改的就是 `etc/` 那個檔案：

```
# etc/gem.svc.conf，改完 gem.ctl restart
[board Note]
links = etc/

gem.ctl link Note D2D4/D50D/S3FE93553 etc/Welcome_login.0
gem.ctl ls Note D2D4/D50D        # 變成 file；gem.ctl dump 看得到 link 和目標
```

- 只有看板 `links` 列出的路徑開頭可以連；複製時只複製內容，不會把連結帶走。
- 檔案本身不在 gem.svc 的備份裡，`etc/` 要另外備份。

## 常見狀況

- `gem.ctl verify` 有錯：先 `gem.ctl backup`，再 `gem.ctl verify -fix`。
- 當機或斷電後：啟動 gem.svc，再 `gem.ctl verify`。
- 磁碟滿了：調低 `-keep-local`，或刪掉 `db/gem.db/backup/` 裡舊的 checkpoint。
- 不要直接 `tar`/`rsync` 正在使用中的 `gem.pebble`、`contents.pebble`。
