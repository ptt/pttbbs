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
keep = 14
# 哪天順便驗證：sun、1（每月 1 號）、1,15、always、never
verify = 1,15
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

## 升級到 layout 4（UTF-8）

共用的流程（lock + 轉成新 db、鎖住時使用者看到什麼）見
[svc_upgrade.md](../../../docs/guide/svc_upgrade.md)；這裡是 gem.svc 的細節。

新版 gem.svc 的 db 一律存 UTF-8（標題、作者、內文；一字雙色是 SGR 66），每個項目
存成 `fileheader_t` 的各個欄位，`.DIR` 要用時再組出來（`gem.ctl render`、export）；
跟 mbbsd 之間照舊用站台的編碼（Big5-UAO），協定與 C 端都沒變。舊的 db（layout 3，
存 BBS 原本的 bytes）新版 gem.svc 不會開，要用新版 `gem.ctl upgrade` 轉一次。

`gem.ctl upgrade -to <新的 data 目錄> <舊的>` 把舊 db 整份寫成新的 layout 4 db，舊的不動
（也是退路）：內容照存放的順序讀一遍、多核心轉換、依序寫入，不刪任何東西，比就地轉快很多，
但要放得下新舊兩份。舊的可以是一份備份（`db/gem.db/backup/<名字>`，有 `index/`、
`contents/`；唯讀打開，不用先複製），所以 gem.svc 照跑也行。不加 `-to` 是就地轉（慢，
見「直接轉」）。

### 先試（不影響線上）

```
gem.ctl backup try-upgrade                     # 舊版 gem.svc 做 checkpoint
bin/gem.ctl.new upgrade -to /v/gem-try db/gem.db/backup/try-upgrade   # 新版 gem.ctl；量時間、看統計
bin/gem.ctl.new extract-backup -o /tmp/x Test /v/gem-try               # 抽幾個區出來看
```

### 正式升級：lock 後轉成新 db，精華區只停幾秒

升級期間舊版 gem.svc 照常讀取，只是全部鎖成唯讀：

```
gem.ctl lock -all upgrading                    # 用和執行中的 gem.svc 同一版的 gem.ctl
gem.ctl backup before-upgrade
bin/gem.ctl.new upgrade -to db/gem.db.new db/gem.db/backup/before-upgrade
gem.ctl stop                                   # 從這裡起精華區停幾秒
mv db/gem.db db/gem.db.layout3 && mv db/gem.db.new db/gem.db
make -C <src>/bof/service/gem install && bin/gem.svc
bin/gem.ctl unlock -all                        # 鎖跟著寫進新 db 了
```

- 鎖住時使用者可以看精華區，改的時候會看到「精華區維護中，暫時無法修改」：BM 收錄、
  整理、刪除、修改標題都不行；點歌（`SONGO`）的留言照寄出，只是不會放上動態看板
  （會說「精華區維護中」）；`purge` 會跳過。
- 鎖住之後才建立的看板，它的精華區沒有鎖，換上新 db 後也不會在（第一次放東西時才會建）。
- 要多一份 db 的空間（內容大約多三成）。
- 確定沒問題再刪 `db/gem.db.layout3/`；有問題就停掉新版、`mv` 回來、換回舊版程式再
  unlock。
- 中斷了就刪掉 `db/gem.db.new` 重跑（`-to` 不接著做，但整份重跑也快）。

### 停掉 gem.svc 轉（最簡單）

p1、p2 實測 `-to` 約每秒 5,000～8,000 份內容（2000～4500 萬份約一到一個半小時，加上
寫目錄與 verify），停掉 gem.svc 轉就好，不必 lock：

```
gem.ctl stop                         # 確認 gem.ctl ping 失敗
bin/gem.ctl.new upgrade -to db/gem.db.new db/gem.db   # 舊 db 不動，就是備份
mv db/gem.db db/gem.db.layout3 && mv db/gem.db.new db/gem.db
make -C bof/service/gem install && bin/gem.svc
```

這段期間 mbbsd 進精華區會說「精華區暫時無法使用，請稍後再試」，站可以照開。

空間不夠放新舊兩份時，才用就地轉（`gem.ctl backup before-upgrade` 後 `gem.ctl upgrade`
不加 `-to`）：照目錄樹一份份讀寫、刪除舊內容，慢很多（實測每秒只有幾百份）。

### 都要知道的

- 就地轉中斷了（Ctrl-C、當機）直接再跑一次 `gem.ctl upgrade` 會從停下的地方接著做；
  沒跑完之前 gem.svc 不會開這個 db。
- 不是合法 Big5-UAO 的 bytes（圖檔、損毀的檔案）存成 escape（U+F0000 加上該 byte），
  送給 mbbsd 時還原成原本的 bytes（輸出的 `escaped=` 是有這種 bytes 的檔案數）；
  加 `-strip-nul` 會先清掉文字檔裡的 NUL。
- 失敗或 verify 有問題：照下面「整個 db 壞掉」換回 `before-upgrade`，回報問題。
- 標題不再被 `fileheader_t` 的 64 bytes 切掉：db 裡存完整的，只有送給 mbbsd 時才切
  （Big5 沒有的字變 `?`）；mbbsd 只改別的欄位時原本的完整標題會留著。
- `cache/gem/` 裡舊的快取檔不會再用到，會慢慢被淘汰；想立刻清就在 gem.svc 停著時刪掉。

## 轉換或修復內容（convert-plan / convert-apply）

用在：清掉舊硬碟損毀留下的 NUL（`-strip-nul`），或任何自己寫的修復（`-filter`）。
（一字雙色在匯入、升級時就已經轉成 SGR 66，不用再轉。）

### 為什麼分兩步

原本的做法是把整個 db 複製一份、每個內容都轉過再寫進新的 db。在 PTT2 實測：
45,568,677 個內容，跑了 8 小時才讀到 17,400,000 個（每秒約 600 個，已讀
41.5 GB），全部要 20 小時以上，不可能在關站時做完；而其中真的有改的只有
670,530 個（約 4%）。所以改成：

1. **convert-plan**：站照開，拿備份慢慢讀，只把「有改的內容」存進 patch
   （以舊內容的 hash 為 key、存新內容）。可以中斷，再跑一次會接著做。
2. **convert-apply**：站照開（由 gem.svc 套用），把 patch 直接寫進 prod 的 db：還在的
   舊內容換成新內容、備份之後才新增的少數內容當場用同樣的方式轉、改寫用到它們的
   目錄。不必重寫沒改的 96%，也不用多一份 db 的空間。

### 一步完成：gem.ctl convert

不想等 plan 讀備份（PTT2 要好幾小時）的話，`convert` 把兩步合成一步：直接讀線上 db
的內容、邊讀邊轉，用法跟 convert-plan 的條件一樣，做法跟 convert-apply 一樣（依區、
每份 commit、站照開）：

```
gem.ctl backup pre-convert
gem.ctl convert -strip-nul -pause 1s  # gem.svc 在跑就由它做；進度在它的 log
gem.ctl verify
```

- 不需要備份、也不留 patch；但會在 gem.svc 服務時讀遍所有內容（隨機讀），比較吃 IO。
  想先看會改哪些、或要在離峰前先算好，還是用 convert-plan / patch-ls / convert-apply。
- 中斷了重跑即可：已轉好的內容轉第二次不會再改（filter 要冪等）。

備份之後 prod 的變動不會被蓋掉：內容是用 hash 找的，改過的內容 hash 已經不同，
patch 碰不到；備份之後才刪掉的內容就略過。注意 patch 是「改內容」不是「改位置」：
同一份內容（複製、轉錄）在每個地方都會一起改。

### 步驟

```
# 1. 站照開，從最新的備份做 patch（可中斷、重跑會接著做）
gem.ctl convert-plan -strip-nul backup/gem/daily-<日期> /home/bbs/gem.patch
# 先看要改哪些、改成怎樣
gem.ctl patch-ls   /home/bbs/gem.patch backup/gem/daily-<日期> | less
gem.ctl patch-diff /home/bbs/gem.patch backup/gem/daily-<日期> SYSOP D1A2/M.123.A.456

# 2. 套用前：用更新的備份再跑一次，只會讀上次之後新增的內容（很快；可省略）
gem.ctl convert-plan backup/gem/daily-<新日期> /home/bbs/gem.patch

# 3. 套用（站照開）
gem.ctl backup pre-convert         # checkpoint，幾秒
gem.ctl convert-apply -pause 1s /home/bbs/gem.patch   # 進度在 gem.svc 的 log
gem.ctl verify
```

- 重跑時不用再給參數，會用 patch 裡記的；給了不一樣的參數會拒絕（換一個 patch 目錄）。
- `-limit N`：改到 N 個就停，拿來試；這種 patch 不完整，convert-apply 會拒絕，再跑一次
  （不加 `-limit`）就會補完。
- 只處理部分內容：`-root SYSOP,Note`（含垃圾桶）、`-match 'regexp'`（Go 語法，對
  db 裡的 UTF-8 內文）、`-min-size`、`-max-size`。
- convert-apply 失敗或 verify 有問題：照「整個 db 壞掉」換回 `db/gem.db/backup/pre-convert`。
- 依序套用：`-strip-nul`、`-filter`。
- plan 讀到備份裡「index 有、內容卻不完整」的 blob（`has 0 of N bytes in the backup`）會記下來
  繼續跑（輸出的 `missing=`），apply 時改從線上的 db 讀來轉。這是 2026-12-04 以前的備份可能
  有的問題：備份時剛好有內容被刪，index 是刪之前、contents 是刪之後；之後的版本備份時會
  暫停刪除，不會再有。

### convert-apply 怎麼套用

gem.svc 在跑就由它套用（`APPLY_PATCH`）；沒在跑（`gem.ctl stop` 之後）就由 gem.ctl 直接改
`db/gem.db`（或給的目錄），做法一樣，結束時自己 verify。

一個區一個區做，大區依目錄切成每份最多 `-max-entries`（預設 20000）個 entry。每份先在
snapshot 上算好要改的一切（不拿寫入鎖），最後才拿鎖 commit：

- **讀永遠不受影響**；寫只在每次 commit 那一下等待（寫入鎖全站共用，那一下所有板的
  精華區寫入都要等）。
- commit 前只比對這份要改寫的目錄，別的區有寫入不影響；同一區剛好有人寫就重算這份。
- 先做各區，再做被好幾處共用的目錄（複製來的、dedupe-dirs 合併的），每個也是一份；
  totals 會沿所有上層更新（開始時先循序讀一遍全部目錄，記下誰是誰的上層）。
- 中斷了重跑即可，已轉好的會自然跳過。`-pause` 讓每份之間休息，讓 compaction 跟得上。
- `-workers`（預設 8）：同時算幾份（讀取平行，commit 輪流）。磁碟慢（每次讀 1 ms 以上）時
  主要靠這個；碰到彼此改到同一個上層的，會留到該輪最後一個一個做。
- 進度在 gem.svc 的 log：每 30 秒一行 `N/M tops`，每輪（先各區、再共用的目錄）結束一行。
- 結果跟關站做一樣：新內容依舊內容的順序寫入，不改日期，共用的目錄照樣共用。
- 還是先 `gem.ctl backup`。patch 目錄要 gem.svc 的使用者讀得到；有 `-filter` 的話
  filter 由 gem.svc 執行（處理 plan 之後新增的內容）。
- 匯入（import）進行中會拒絕；同時只能跑一個。
- 舊內容刪掉後，空間要等 Pebble 的 compaction 才真的回收；急的話離峰跑
  `gem.ctl compact contents`（會重寫整個 contents，很吃 IO）。

### 自己寫 filter

`-filter '指令'` 會用 `sh -c` 跑**一個**常駐的程式，所有內容都問它（每個內容 fork 一次
會跑好幾天）。gem.ctl 從它的 stdin 一次送一個內容，它從 stdout 回答；長度都是 4 bytes
big-endian：

| 方向 | 格式 |
|---|---|
| gem.ctl → filter | `u32 長度` + 內容 |
| filter → gem.ctl：不改 | 1 byte `0x00` |
| filter → gem.ctl：改 | 1 byte `0x01` + `u32 長度` + 新內容 |

- 內容是 db 存的樣子：UTF-8（不是文字的 bytes 是 escape，U+F0000 加上該 byte）；環境變數 `GEM_ENCODING` 是 `utf8`。
- stdin 結束（EOF）就結束程式。log 寫 stderr，**不要**寫 stdout。
- 每回答一個就 flush stdout，不然 gem.ctl 會等不到。
- 同樣的輸入一定要給同樣的輸出（convert-apply 會用同一個 filter 轉備份之後新增的內容），
  而且最好轉第二次不會再改（已經改好的回 `0x00`）。apply 發現「A 改成 B、B 又要改」會拒絕。
- 不用改的就回 `0x00`，不要原樣回 `0x01`。
- convert-apply 時 filter 也要在、而且是同一個版本（patch 只記指令，不記程式內容）。

範例（`examples/filter.py`，把一段字換成另一段）：

```python
import os, struct, sys
enc = 'big5' if os.environ.get('GEM_ENCODING') == 'big5' else 'utf-8'
old, new = (s.encode(enc) for s in sys.argv[1:3])
inp, out = sys.stdin.buffer, sys.stdout.buffer
while True:
    head = inp.read(4)
    if len(head) < 4:
        break
    data = inp.read(struct.unpack('>I', head)[0])
    if old in data:
        data = data.replace(old, new)
        out.write(b'\x01' + struct.pack('>I', len(data)) + data)
    else:
        out.write(b'\x00')
    out.flush()
```

```
gem.ctl convert-plan -filter "$BBSHOME/bin/filter.py 站規 站務規則" -root SYSOP -limit 20 \
    backup/gem/daily-<日期> /tmp/test.patch
gem.ctl patch-ls /tmp/test.patch backup/gem/daily-<日期>
```

外部 filter 每個內容都要來回一次，比內建的慢：先用 `-root`、`-match`、大小縮小範圍。


## 合併相同的目錄（dedupe-dirs）

`man/` 時代 copy-paste 精華區目錄是整棵樹實際複製，import 後每份都是獨立的目錄（PTT1、PTT2
各約 170 萬個；`gem.ctl sharing -same-dirs <備份>` 的 `same dirs:`）。`dedupe-dirs` 把內容
完全相同的目錄改成共用一份，等於當年是用 gem.svc 貼上的；之後有人改其中一處，只會複製那一份。

```
gem.ctl dedupe-dirs -n backup/gem/daily-<日期>    # 只算：幾組、幾個會被合併
gem.ctl backup pre-dedupe
gem.ctl dedupe-dirs -pause 100ms                   # 由 gem.svc 做，站照開；進度在它的 log
gem.ctl verify
```

- 相同：每個 entry 的欄位（標題、owner、日期字串、filemode 等）、種類、內容、連結目標都一樣，
  底下的目錄也相同。entry 的時間（`Mtime`）不比，合併後用留下的那份（最早建立的）的時間。
- 各區最上層的目錄不合併（空的區還是各一份）。
- 先走一遍全部的區算 hash（PTT1 約 50 分鐘，不拿寫入鎖），再分批改寫上層目錄、每批 commit；
  這段期間被改過的目錄會跳過（輸出的 `skipped=`），之後再跑一次即可。
- 被合併掉的目錄由背景回收（`gem.ctl pending` 看剩多少）。
- 跟 convert-apply 誰先誰後都可以。
## 從備份取回（只看）

`extract-backup` 直接唯讀讀備份，不用開 gem.svc，寫出來的檔案跟 `export`
一樣（`.DIR`、`M.*`、`D*/`，站台的編碼，通常是 Big5）：

```
gem.ctl extract-backup -list backup/gem/daily-<日期>                     # 備份裡有哪些精華區
gem.ctl extract-backup -o /tmp/restore/Test Test backup/gem/daily-<日期>
gem.ctl extract-backup -trash -o /tmp/restore/Test.trash Test backup/gem/daily-<日期>   # 當時的垃圾桶
```

輸出目錄要是新的或空的。

## 查壞資料

`gem.ctl dump` 把每個項目寫成一行 JSON（標題是 db 裡的 UTF-8），給 jq 或 script 用。
不加 `-backup` 時會請 gem.svc 做一個 checkpoint，讀完就刪，不碰線上資料：

```
gem.ctl dump > /tmp/gem.jsonl                                    # 全部
gem.ctl dump -trash -raw Test                                    # 一個區、連垃圾桶、組出來的 header
gem.ctl render Test D1A2 | xxd | less                            # 某個目錄組出來的 .DIR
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
