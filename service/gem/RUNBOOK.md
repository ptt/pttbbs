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

在備份的複本上開第二個 gem.svc（用自己的 socket），不會動到正在用的那個：

```
S=$BBSHOME/backup/scratch/gem-restore
mkdir -p $S
cp -al backup/gem/daily-<日期>/index    $S/gem.pebble
cp -al backup/gem/daily-<日期>/contents $S/contents.pebble
find $S -type f ! -name '*.sst' -exec sh -c 'cp -p "$1" "$1.new" && mv "$1.new" "$1"' _ {} \;
bin/gem.svc -D -datadir $S -socket /tmp/gem-restore.sock -log /tmp/gem-restore.log &
gem.ctl -socket /tmp/gem-restore.sock ls Test
gem.ctl -socket /tmp/gem-restore.sock export Test /tmp/restore/Test
```

用完 `kill %1` 並刪掉 `$S`。`find` 那行不能省：Pebble 會直接改寫非 `.sst`
的檔案，硬連結會連備份一起改壞。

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

## 常見狀況

- `gem.ctl verify` 有錯：先 `gem.ctl backup`，再 `gem.ctl verify -fix`。
- 當機或斷電後：啟動 gem.svc，再 `gem.ctl verify`。
- 磁碟滿了：調低 `-keep-local`，或刪掉 `db/gem.db/backup/` 裡舊的 checkpoint。
- 不要直接 `tar`/`rsync` 正在使用中的 `gem.pebble`、`contents.pebble`。
