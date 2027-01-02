# PTT BBS [Current] Updating Log

This file is encoded in UTF-8.

這裡是 PTT Current 的重大更新記錄，主要是「檔案格式」或位置的重要改變，通常是更新程式碼時要注意一起更新的部份。

跟著 Current 一起升級的朋友們要注意是否有跨過下列的版號，若有請依序手動更新。會列在這裡的版號，強烈建議先整個關站再更新。

> [!NOTE]
> - 最新的版本目前是放在 GitHub 上：[https://github.com/ptt/pttbbs](https://github.com/ptt/pttbbs)
> - 每則記錄的標題都寫了它對應的 commit（push 之後附上 GitHub 連結）。比你目前執行的版本新的每一則都要做，由舊到新（由下往上）依序處理。
> - `rXXXX` 的版號是 SVN 時代的，目前已沒有簡單方法對應回去。
> - 升級時的檔案很多在 `upgrade/` 目錄底下（說明見 `upgrade/README.md`），若是有 `*.c` 的，多半用 `make XXXX` 就可以編譯出來，如：
>   ```bash
>   make convert_utf8
>   ```

---
## feat(geoip)!: Replace fromd by geoip.svc

**故鄉和國家改由 `geoip.svc` 查，`daemon/fromd` 拿掉了。設定沒改的話會沒有故鄉和國家，編譯時不會提醒**

1. `pttbbs.conf`：拿掉 `FROMD`（`CONFIG_FROMD`、`FROMD_ADDR`），改成 `#define CONFIG_GEOIP_SVC 1`。
2. 重新編譯安裝。libGeoIP、libmaxminddb 不再需要（`ENABLE_GEOIP_DB`、`ENABLE_MAXMIND_DB` 也沒有了）。
3. 取得國家資料，再啟動：

   ```bash
   bin/geoip.ctl update      # 寫到 db/geoip.db/country.mmdb
   bin/geoip.svc             # 之後 svc.ctl start-all 會啟動它
   bin/geoip.ctl lookup 140.112.172.1
   ```

4. 更新 mbbsd 和 bof.svc；舊的 mbbsd 都離線後停掉 fromd。
5. 開機 script 拿掉 `daemon/fromd/fromd`；crontab 的 `killall -HUP fromd` 改成每月一次
   `bin/geoip.ctl update`（範本在 `sample/crontab`）。

> - `etc/domain_name_query.cidr` 照用，改了幾秒內會自己重讀。
> - 使用者名單上，查不到故鄉的人以前顯示 IP，現在顯示國家（都查不到才顯示 IP）。
> - 國名改用 Unicode CLDR 的台灣譯名，有些和以前不同（例如「澳大利亞」變成「澳洲」、「韓國」變成「南韓」）。
> - 網頁發的文章和信也會記下國家，在 BBS 裡看得到，和 BBS 發的一樣。
> - 國家資料預設來自 ip-location-db 的 `user-country`（公眾領域，不需標示來源）。主機不能連外網，或要改用別的資料，
>   見 `service/geoip/README.md`。

---
## feat(ticket): Tell of penalties from templates

**罰單、停權、砍帳號的公告和信都改用範本，沒有內建的文字；沒裝範本就不會公告，也不會寄信**

1. 更新程式前，先在 `sample/etc` 執行 `make install`（不會蓋掉站上已有的檔案），再照站上需要修改：
   - `etc/posts/violatelaw`、`etc/mails/violatelaw`：站長、警察開的（BBS 和網頁）。
   - `etc/posts/spam_ban`、`etc/mails/spam_ban`：系統自己開的（content.svc 和 `bin/spam_admin`）。
2. mbbsd、bof.svc 和 `util/` 一起更新。

> - 標題和內文照舊（`[報告] 帳號:理由 判決`），但沒有顏色。作者一律是：公告 `[Ptt法院]`，信 `[系統通知]`（以前是 `[Ptt警察局]`）。
> - 範本有問題時照樣處分，沒公告的原因和處分內容記在 `log/notice.log`（`bin/spam_admin` 則什麼都不做）。

---
## feat(register)!: Put the code in the mail

**驗證碼改寫在信件內文，不再放主旨。範本 `etc/reg/verification`、`etc/reg/recover` 一定要有 `{code}`，沒改就不會寄信，也就無法註冊或重設密碼**

1. 先改好範本：照 `sample/etc/reg/` 改自己的，或直接複製過去（`make install` 不會蓋掉站上已有的）。
2. 馬上重啟新的 register.svc（`bin/register.ctl restart`；已寄出還沒輸入的驗證碼會失效），再看
   `log/register.svc.log` 有沒有 `WARNING: no mails for`。舊的 register.svc 不認得 `{code}`，會照樣寄出去，
   所以兩步要接著做。
3. 更新 mbbsd。舊的也能用，只是範本有錯時會說「請稍後再試」，不會請人到 SYSOP 回報。

> - 可以用的 `{...}` 寫在範本開頭的註解（`#`，不會寄出去）。寫了不認得的也不會寄信。
> - 範本之後再改不用重啟。
> - `etc/reg/recover_id` 可以不改；想自己決定帳號清單的位置時用 `{ids}`。

---
## refactor(register)!: Set the methods in its config

**開放哪些帳號認證方式改寫在 `etc/register.svc.conf` 的 `methods`，不再讀 `etc/reg.methods`；沒設定就全部不開放**

1. 把 `etc/reg.methods` 有開的項目依序寫到 `etc/register.svc.conf`，例如 `methods = manual, email, sms`
   （`prg_sms` 已經拿掉，留著 register.svc 會無法啟動）。
2. mbbsd、register.svc 與 gw-http 一起更新，register.svc 先換；新的 mbbsd、gw-http 遇到舊的 register.svc
   會說暫時無法使用。
3. 舊的 mbbsd 都離線後，可以刪掉 `etc/reg.methods`，以及 `pttbbs.conf` 的 `USE_SMS_VERIFICATION`（已經沒有作用）。

> - 有列 `sms` 但沒設 `sms-insert-addr` 或沒有條款 `etc/reg.sms.notes` 時不會開放，`log/register.svc.log` 會說明。
> - 之後要開關認證方式，改完要 `bin/register.ctl restart`；已寄出還沒輸入的信箱驗證碼會失效，要請使用者重寄。

---
## feat(register)!: Accept by SMS on the web

**手機認證也能在網頁上做（gw-http、hane-ui）；`SMS_URL` 從 `pttbbs.conf` 搬到 `etc/register.svc.conf`**

沒開手機認證的站不用做任何事。有開 `USE_SMS_VERIFICATION` 的站：

1. `pttbbs.conf` 的 `SMS_URL` 拿掉（留著會編譯失敗），改在 `etc/register.svc.conf` 寫 `sms-url = <原本的網址>`。
2. mbbsd、register.svc、bof.svc 與 gw-http 要一起更新；gw-http 比 bof.svc 新時，網頁上驗證成功卻無法通過認證
   （更新 bof.svc 後，驗證碼還沒過期就可以再輸入一次）。

網頁依 `etc/reg.methods` 的 `sms` 與條款 `etc/reg.sms.notes` 決定要不要提供，不看 `USE_SMS_VERIFICATION`；
不想在網頁開放就要從 `etc/reg.methods` 拿掉 `sms`。

---
## refactor(mail)!: Always use mailbox.svc

**信箱一律由 mailbox.svc 保管，不再支援只用檔案的信箱；**

- 已經開過 `CONFIG_MAILBOX` 或 `CONFIG_NEST` 的站：不用做任何事。
- 還沒開的站：**編譯新版之前**先照下面 "mailbox: 信箱改由 mailbox.svc 保管" 一節匯入信箱。
  沒匯入就換新版，使用者會看不到舊信。大站可以不停站匯入，見 `bof/service/mailbox/RUNBOOK.md`。

`bin/svc.ctl start-all` 一定會啟動 mailbox.svc；cron 要有 `bin/mailbox.ctl purge -days 30` 清垃圾桶（見 `sample/crontab`）。

---
## refactor(config)!: Take texts out of the config

**`pttbbs.conf` 除了註解與 `BBSNAME` 之外只能是純 ASCII，不然編譯時會報錯並指出行號；前進站畫面改放 `etc/inscreen`**

編譯前先修改 `pttbbs.conf`：

- `INSCREEN`：拿掉，內容改放 `$BBSHOME/etc/inscreen`（Big5，一般文字檔，不必寫 `\r\n` 與引號）。修改後一秒內生效，
  不用重新編譯。沒有這個檔案時顯示一行「【站名】◎(網址, IP)」。不想顯示的站照舊用 `NO_INSCREEN`（mbbsd）與
  `LOGIND_NO_INSCREEN`（logind）。以前為了回應連到 80 port 的瀏覽器而加的 `HTTP/1.1 200 OK` 不需要了。
- `MONEYNAME`、`RECYCLE_BIN_NAME`：拿掉。全站統一，定義在 `include/common.h`。
- `STR_BAN_NOTICE_BOARDS`：改成 ASCII，例如 `"ViolateLaw / ID_Finance"`。
- `BBSMNAME2`、`EXP_CCW_MOTD`：拿掉，已經沒有程式使用。

罰單公告的看板可以用 `BN_VIOLATELAW` 指定（預設 `ViolateLaw`）。

---
## feat(content)!: Ask content.svc in UTF-8

**有開 `CONFIG_CONTENT_SVC` 的站：mbbsd、bof.svc 與 content.svc（service-private）要一起更新**

詢問 content.svc 的協定改成 UTF-8，舊版和新版互不相通；不通時**什麼都不會過濾**，使用者看不出來。
關鍵字、看板規則與網址清單不用轉換，Big5 或 UTF-8 都可以。沒開的站不用做任何事。

```bash
# 1. 停站，編譯並安裝 pttbbs 與 service-private
make && make install
# 2. 啟動後確認沒有版本不合的記錄（mbbsd 要重新登入才會是新版）
grep 'not a request' log/content.svc.log; cat log/content.error.log; grep 'not filtered' log/bof.svc.log
```

---
## feat(nest): Zero unknown old persons and count

**線上轉換：把 nest 裡對不到的舊格式作者轉成 0（不需關站）**

```bash
# 1. 檢查各儲存還剩幾筆舊格式（唯讀，可線上跑）
bin/nest.ctl count-persons
# 2. 線上轉換（可隨時 stop 再 start 續跑；改為 0 的清單會先寫入 db/nest.db/upgrade-persons-zero-*.tsv.gz）
bin/nest.ctl upgrade-persons start
bin/nest.ctl upgrade-persons status
# 3. 如需還原：停下轉換後，指定清單檔還原
bin/nest.ctl upgrade-persons restore db/nest.db/upgrade-persons-zero-<時間>.tsv.gz
```

---
## feat(person)!: Drop userec_t row and split history DB (layout 7)

**停站更新：`person.db` 升為 layout 7（拆掉 `userec_t` 列、歷史搬到 `history/`、區分移除與永久清除）**

```bash
# 1. 停掉 person.svc（或整個站 bin/svc.ctl stop-all），編譯並安裝
make && make install
# 2. 離線轉換並逐帳號驗證（約 1.5 分鐘，需 db/person.db/core 約 1.5 倍空間）
bin/person.ctl upgrade
# 3. 啟動服務
bin/svc.ctl start-all
```

- `upgrade` 會自己看目前的 layout 依序升到最新，中途失敗可重跑；舊資料庫留在 `db/person.db/core.v6`，確認沒問題後可刪。
- `etc/person.svc.conf` 的 `[backup]` 可另設 `keep_history` 與 `keep_history_local` 分開控制 `history/` 備份保留數。

---
## refactor: Split the BBS into bof, site and mbbsd

**整個關站更新：服務之間的協定全部換新，`bof.svc` 成為必要的服務**

`bof/` 是不知道 BBS 的函式庫與服務，`site/` 是本站的資料與規則，`mbbsd/` 只管畫面。
新舊版不能互通，`mbbsd`、`logind`、`util/`、`service-private` 與所有服務要一起更新。

```bash
# 1. 用舊的 .ctl 做完備份，在舊的原始碼清掉編譯結果
make clean
# 2. 關掉整個站（mbbsd、logind 與所有服務，可用 bin/svc.ctl stop-all），再更新、編譯並安裝
make && make install
# 3. person.db 的文字轉成 UTF-8；要 db/person.db/core 約三倍的空間
bin/person.ctl upgrade
# 4. 開站（shmctl init 會呼叫 bin/svc.ctl start-all，啟動包含 bof.svc 的所有服務；之後可用 bin/svc.ctl ping-all 檢查）
bin/shmctl init
# 5. 開站後，用過 import-register-log 的站再跑一次，補上退回的理由與審核者
bin/person.ctl import-register-log register.log
```

- `upgrade` 中途失敗可以重跑。舊資料庫留在 `db/person.db/core.big5`，確認沒問題後可刪；還原更早的備份後也要再轉一次。
- 權限規則都在 `bof.svc`：它沒有執行時，`mbbsd` 看不到看板，也不能發文、寄信或管理。
- 要審核註冊單的站長，請自己加上 `PERM_ACCOUNTS` 或 `PERM_ACCTREG`，只有 `PERM_SYSOP` 不能再審。清除、改名與還原帳號改為要 `PERM_ACCOUNTS`，不再是 `PERM_BOARDS`。
- 註冊只收台灣的地址，`etc/regnotes/front`、`etc/regnotes/address` 若提到國外地址請修改。
- 沒有 `etc/passwdchanged` 的站，請從 `sample/etc/` 複製。
- 自己寫的程式若直接連服務的 socket，請改用 `bof/include/svcmsg.h`（C）或 `bof/lib/svcrpc`（Go）；讀 `.ctl metrics` 的監控程式也要跟著改。

---
## feat(nest): Archive old posts of full boards

**看板過多的舊文章改為封存，不再用 `bin/expire` 刪除：要改 crontab**

- 更新 crontab（見 `sample/crontab`）：拿掉 `bin/expire`，加上 `nest.ctl archive-posts` 與 `archive-deleted`。第一次先用 `-dry-run` 看會封存多少篇：
  ```bash
  bin/nest.ctl archive-posts -keep 100000 --all -dry-run
  ```
- 新版 `nest.svc` 第一次啟動時會重建索引，完成前不會回應：4,870 萬篇約 6 分鐘，多用 4.4 GB 磁碟。
- 在封存的文章留言或修改要付費，可在 `pttbbs.conf` 用 `ARCHIVE_COMMENT_COST`、`ARCHIVE_EDIT_COST` 調整（0 為不開放）。
- 更新後不要退回舊版的 `nest.svc`：新文章的檔頭改為顯示時產生，舊版會沒有檔頭。

---
## fix(nest): Repair creator names kept in Big5

**管理員：nest.svc 裡 Big5 的作者名稱轉成 UTF-8**

舊版 BoF 把系統發文者（`[Ptt警察局]`、`[馬路探子]` 等）的名字以 Big5 送進 nest.svc，
Lemmy API 會顯示成亂碼。更新後，站照開執行一次：

```bash
bin/nest.ctl repair-names
```

可重跑；詳見 `bof/service/nest/RUNBOOK.md` 的「作者名稱是 Big5」（推文另有 `-comments`，很慢）。

---
## util: Rename toplazyBM to check_inactive_bm

**管理員：`toplazyBM` 改名為 `check_inactive_bm`**

- 程式 `bin/toplazyBM` 改名為 `bin/check_inactive_bm`（可移除舊的 `bin/toplazyBM`、`etc/toplazyBM`、`etc/firelazyBM`）。
- 輸出檔改為 `etc/inactive_bm` 與 `etc/removed_bm`；編譯巨集 `LAZY_BM_LIMIT_DAYS` / `LAZY_BM_MIN_ALERT_DAYS` 改名為 `INACTIVE_BM_LIMIT_DAYS` / `INACTIVE_BM_MIN_ALERT_DAYS`。
- `sample/etc/report.conf` 的 `[toplazyBM]` 改名為 `[inactive_bm]`，貼文標題改為「久未上站板主名單」；crontab 請改為 `bin/postreport.py inactive_bm`。

---
## feat(util): Standardize report tools as rpt_*

**管理員：報表工具統一命名為 `rpt_*`**

- `bin/permreport` 改名為 `bin/rpt_perm`。
- 新增 `bin/rpt_email`（近期信箱認證報表，原 `pttutils/email_report`）與 `bin/rpt_brdlimit`（看板發文限制報表，原 `pttutils/brdlimit_report`）。
- `sample/etc/report.conf` 已同步更新為 `bin/rpt_perm`，並加入 `[email]` 與 `[brdlimit]` 區塊；若站上已自建 `etc/report.conf`，請記得同步更新指令名稱（並可移除舊的 `bin/permreport`）。

---
## feat(util): Add unified postreport.py script

**管理員：`permrpt.sh` 與 `toplazyBM.sh` 整併為 `postreport.py`**

兩支報表張貼腳本已移除，改由 `bin/postreport.py` 讀取 `etc/report.conf`（範本在 `sample/etc/report.conf`，Big5 編碼）執行報表並呼叫 `bin/post`：

- 請確認 `etc/report.conf` 已從 `sample/etc/report.conf` 安裝（`make install` 只會在檔案不存在時複製），站方自訂報表也可加入其中。
- 請將 crontab 中的 `bin/permrpt.sh`、`bin/toplazyBM.sh` 分別改為 `bin/postreport.py perm`、`bin/postreport.py inactive_bm`。

---
## refactor: Rename PERM_LOGINOK to PERM_ACCEPTED

**開發者：`PERM_LOGINOK` 改名為 `PERM_ACCEPTED`**

帳號認證的權限照 Lemmy 的 `local_user.accepted_application` 改名，值（`000000000020`）、權限字母與
資料都不變。站上自己改過、用到 `PERM_LOGINOK` 的程式要跟著改名，否則編譯會失敗。

> - 查詢網友時一律顯示對方「尚未通過認證」（原本要在 `pttbbs.conf` 定義 `SHOW_LOGINOK`，PTT1、PTT2 都有開），
>   `SHOW_LOGINOK` 不再使用，可以從 `pttbbs.conf` 刪掉。

---
## feat(ui): Name signing up, verifying and approving apart

**畫面用語：分清楚「註冊帳號」「驗證」「帳號認證」**

畫面、信件範本與工具說明的用語改成和 Lemmy、Discourse、Google 一致：

- 註冊（帳號）：用 `new` 建立帳號。
- 驗證：證明收得到信箱或手機，用「驗證碼」（原本多叫「認證碼」）；2FA 叫「兩步驟驗證」。
- 帳號認證：取得 PERM_ACCEPTED（Lemmy 的 `accepted_application`），方式有信箱自動認證（原「信箱認證」）、
  手機認證、註冊認證申請單（站長核准或退回）；撤銷認證就是退註。
- `justify` 叫「認證紀錄」；person.svc 記下的信箱、手機叫「驗證資料」（(0)Admin 的「搜尋驗證資料庫」）。

> - 依畫面文字判斷的外部程式（機器人、測試）要跟著改，例如「請輸入認證碼」改為「請輸入驗證碼」、
>   「是否接受此資料」改為「是否核准此申請單」、`[已註冊]` 改為 `[已認證]`；`bin/showuser` 的「電子信箱」
>   「認證資料」改為「聯絡信箱」「認證紀錄」，權限名稱「註冊程序認證」「不允許認證碼註冊」改為
>   「帳號已認證」「強制人工審核」。
> - 資料格式沒有變動。

**範本：註冊與帳號認證的範本搬到 `etc/reg/`，兩封「認證通過」信併成一封**

| 舊檔 | 新檔 | 用途 |
|---|---|---|
| `etc/register` | `etc/reg/sign_up` | `new` 註冊帳號時的填寫範例 |
| `etc/registermail` | `etc/reg/verification` | 所有驗證碼信（register.svc 寄出） |
| `etc/recovermail` | `etc/reg/recover` | `/recover` 重設密碼的驗證碼信 |
| `etc/forgotidmail` | `etc/reg/recover_id` | `/recover` 找回帳號 ID 的信 |
| `etc/registered`、`etc/registeredmail` | `etc/reg/accepted` | 帳號認證通過的站內信（站長核准、信箱、手機都寄這封） |

程式只讀新檔，不會自己搬，請在重啟 register.svc 與 mbbsd 之前手動複製：

```bash
cd $BBSHOME
mkdir -p etc/reg
# 舊 mbbsd 還在跑時會讀舊檔：先複製，舊 mbbsd 都結束後再刪舊檔
for m in register:sign_up registered:accepted registermail:verification \
         recovermail:recover forgotidmail:recover_id; do
    [ -f etc/${m%%:*} ] && [ ! -e etc/reg/${m#*:} ] && cp -p etc/${m%%:*} etc/reg/${m#*:}
done
make -C ~/pttbbs/sample install    # 只補站上沒有的檔案（例如 recover、recover_id），不會蓋掉
# 範本的用語也改了，比對後手動更新：
cd ~/pttbbs/sample/etc
for f in reg/verification reg/accepted reg/recover reg/sign_up email/auto_approve.notice \
         goodbye editable regnotes/front regnotes/name; do
    diff -u "$BBSHOME/etc/$f" "$f"
done
```

> - `etc/reg/verification` 用在所有驗證碼（註冊帳號、改聯絡信箱、信箱自動認證、解除閒置、確認原信箱），
>   舊的 `registermail` 寫著「到 (U)->(R) 填入認證碼即可通過認證」，建議換成新版。
> - 沒有新檔時：驗證碼信只有一行英文「Your code is in the subject.」，註冊時不顯示填寫範例，認證通過的站內信
>   沒有內容。
> - `etc/registeredmail` 不再使用；`make -C sample install` 以前沒有裝過的站（例如 PTT2 沒有 `recovermail`、
>   `forgotidmail`），用它補上即可，已有的檔案不會被蓋掉。

---
## feat(person): Keep the registration history

**person: 分得出「從未認證」「已認證」「曾認證但被退註」，認證歷史永久保留**

person.svc 記下每次取得、失去帳號認證（PERM_ACCEPTED）的時間、原因與 justify，永久保留；
`bin/person.ctl history <ID>` 顯示目前是「從未認證」「已認證」或「曾認證、現在被退註」與每一筆變更。
被退註的帳號在清理與閒置規則上都當作已認證（未認證 30 天的規則只用在從未認證的帳號）。
對外（Lemmy 的 local_user）的欄位：`accepted_application`（目前有 PERM_ACCEPTED）、`email_verified`、
`bbs_first_accepted`（第一次認證的時間，退註後仍保留；0 表示從未認證；升級前時間不明的用 firstlogin）。

升級時第一次匯入 `.PASSWDS`，符合下列任一項的帳號標成「曾認證」：有 PERM_ACCEPTED、justify 是完成時寫的
（`<E-Mail>:`、`<SMS>:`、`[審核者] 日期`、舊的審核者 ID 等；`<Manual>`、`<Email>`、空白不算）、
有 PERM_NOREGCODE（退註時常一併打開）、regmaild 的 verifydb 有這個帳號的認證、註冊單紀錄有這個帳號
建立後的「Approved」。

```bash
# 註冊單審核紀錄（FN_REGISTER_LOG）不在 $BBSHOME/register.log 的站，第一次啟動時指定：
bin/person.svc -import-register-log <路徑>
```

> - 量（PTT1 12/18）：沒有 PERM_ACCEPTED 的 67 萬個帳號裡，約 1.5 萬個判為曾認證（其中約 6,600 個只有
>   PERM_NOREGCODE 這項證據），其餘照從未認證處理。
> - 升級之前就已經遺失所有證據的退註帳號，會被當成從未認證。

---
## feat(person): Clear disposable contact emails

**person: 清掉帳號現有的拋棄式聯絡信箱**

`person.ctl clear-disposable-emails` 把聯絡信箱屬於拋棄式網域（register.svc 的清單）的帳號清成沒有信箱，
這些帳號下次登入時要設定新的；`restore-emails` 不會補回拋棄式信箱。

```bash
# 先看、再清（清成沒有信箱，下次登入要設定新的），再補回舊信箱
bin/person.ctl clear-disposable-emails -n | wc -l
bin/person.ctl clear-disposable-emails
bin/person.ctl restore-emails <被盜之前的 PASSWDS 備份>
```

---
## feat(register): Move SMS into register.svc, no C++

**register: 手機認證改由 register.svc 處理，mbbsd 不再需要 C++**

手機認證（`USE_SMS_VERIFICATION`）改由 register.svc 保存每個人的進度（驗證碼 15 分鐘有效、3 天試一次、
錯 10 次作廢，放在 `$BBSHOME/db/register.db/sms/`）、把驗證碼交給站方的簡訊服務、經 person.svc 記錄手機
（一支手機一個帳號）。畫面改寫成 C（`mbbsd/register_sms.c`），mbbsd 不再有 C++：
`register_sms.cc`、`common/fbs`（flatbuffers）、`USE_MBBSD_CXX` 都拿掉了。

```bash
# pttbbs.conf 的 SMS_INSERT_* 搬到 etc/register.svc.conf（還留在 pttbbs.conf 會編譯失敗）：
#   SMS_INSERT_SERVER_ADDR -> sms-insert-addr     SMS_INSERT_HOST -> sms-insert-host
#   SMS_INSERT_URI         -> sms-insert-uri      SMS_INSERT_SECRET -> sms-insert-secret
#   SMS_CODE_VALID_SECS    -> sms-code-ttl（例如 15m）
bin/register.ctl restart
```

> - `USE_MBBSD_CXX` 可以從 `pttbbs.conf` 刪掉（留著也沒有作用）；編譯 mbbsd 不再需要 `flatc` 與 C++ 編譯器。
> - `SMS_COOLDOWN_DAYS` 只用在畫面上的提示，實際間隔是 register.svc 的 `sms-cooldown`（預設 72h），兩者要一致。
> - 舊程式放在 `jobspool/sms.*` 的進行中的認證不會接續（使用者重新開始即可），可以刪掉。

---
## feat(register): Move /recover into register.svc

**register: `/recover` 改由 register.svc 比對信箱，並可以用信箱找回 ID**

`/recover` 改由 register.svc 判斷，每個站都有（`USE_VERIFYDB_ACCOUNT_RECOVERY` 已移除）：帳號驗證過這個信箱（目前或以前的）、
且沒被刪除，才寄出重設密碼的驗證碼；不論有沒有對上，畫面與等待時間都一樣，驗證碼錯 3 次作廢。新增
「忘記帳號 ID」：輸入信箱，把以它為聯絡信箱的 ID 寄過去。畫面改寫成 C（`mbbsd/recover.c`），
`/recover` 不再需要 `USE_MBBSD_CXX`。

> - 驗證信改用 `etc/recovermail`（重設密碼）與 `etc/forgotidmail`（找回 ID，沒有這個檔時用英文的
>   預設內文），標題是英文（`BBSENAME`）。
> - 寄送次數和 register.svc 的其他驗證碼一起算（同一個信箱、同一個 IP 每小時的上限）。

---
## feat(person): Lock accounts not used for long

**person: 久未使用的帳號變成「閒置」，要用聯絡信箱收驗證碼才能再用**

帳號不再過期，改為閒置：未認證 30 天、已認證 180 天起（登入天次超過 365 後每 10 天次加 1 天，
最多 365 天）沒有登入的帳號，登入時除了密碼，還要輸入寄到聯絡信箱的驗證碼（register.svc），
通過後恢復正常。舊密碼外洩時，沒有那個信箱也進不來。

> - 設定在 `etc/person.svc.conf`：`inactive-unreg-days`、`inactive-days`、`inactive-max-days`
>   （0：不閒置）。
> - 升級後第一次開站時，最後登入超過門檻的帳號立刻就是閒置的（PTT1 試算：已認證帳號約 52.8 萬個）。
> - 沒有聯絡信箱、且升級後還沒登入過的帳號不算閒置（下次登入時本來就要先設定信箱）。其他沒有
>   信箱的閒置帳號只能由站長解除：`bin/person.ctl unlock <userid>`；`person.ctl inactive <userid>`
>   查詢。PERM_XEMPT 與 guest 不會閒置。
> - 聯絡信箱是拋棄式信箱或網域沒有 MX 的，收不到解鎖驗證碼，也要請站長解除。
> - web 登入遇到閒置帳號回 `bbs_account_inactive`（要先從 BBS 解除）。

---
## feat(person): Let sysops decide on renamed IDs

**person: 站長改 ID 時可以允許相似 ID，也可以釋出舊 ID**

站長在 (0)Admin→(U)ser→(5) 改 ID 時：新 ID 與他人（現在或以前）的 ID 相似時會詢問，確認後照改；
另外會詢問「是否釋出舊 ID 給他人使用」，預設不釋出（和之前一樣永久保留）。釋出的舊 ID 別人可以註冊，
也不再擋相似的 ID；`person.ctl history` 仍查得到它曾屬於誰（標記 released）。

> - 舊文章、信件、推文的作者欄是 ID 字串，釋出後別人註冊這個 ID 時，讀者可能把舊文章當成新的人寫的；
>   有爭議或違規的帳號請不要釋出。
> - 已刪除帳號的 ID 仍然永不釋出；用過的 ID 仍不能被改成（相似 ID 才可以由站長確認）。

---
## feat(register): Register by a listed contact email

**register: 聯絡信箱改成白名單內的信箱時自動通過帳號認證**

驗證過的聯絡信箱只要在白名單（`etc/whitemail`）內就自動通過帳號認證：新註冊時（和以前一樣），以及之後
用 `m` 改聯絡信箱時都是。認證選單的「信箱自動認證」（`etc/reg.methods` 的 `email`）照舊，只收白名單
內的信箱並顯示說明，通過後那個信箱也成為聯絡信箱。

> - 和以前的「信箱自動認證」一樣，有 `PERM_NOREGCODE`、註冊未滿 `REGISTER_MIN_ACCOUNT_DAYS` 天、或以前
>   用信箱認證過（之後被站長取消）的帳號，改聯絡信箱時不會自動通過。
> - 已經有白名單信箱當聯絡信箱、但還沒認證的帳號不會自動通過，要重新設定一次聯絡信箱。
> - 等待審核的註冊單，若帳號已經完成認證，審核時會自動略過（原本就是如此）。

---
## feat(person): Take over regmaild

**person: 拿掉 regmaild，emaildb、相似 ID 檢查、verifydb 改由 person.svc 保存**

regmaild 用 userid 另外記的三樣帳號資料改由 person.svc 以 person ID 保存：註冊驗證過的信箱
（emaildb，由前一則的信箱規則取代，`EMAILDB_LIMIT` 拿掉，要相同上限請設 `email-max-accounts`）、相似 ID 檢查
（regcheck）、帳號的認證紀錄（verifydb）。`daemon/regmaild` 刪掉了。

```bash
# 1. pttbbs.conf 刪掉 USE_EMAILDB、USE_REGCHECKD、USE_VERIFYDB、NO_CHECK_AMBIGUOUS_USERID
#    （留著會編譯失敗）；EMAILDB_LIMIT 不再有作用，也可以刪掉。
# 2. 換上新程式。person.svc 第一次啟動時會自動建相似 ID 的索引（200 萬個名字，數秒）。
# 3. person.svc 跑著時匯入 regmaild 的資料一次（$BBSHOME/emaildb.db；PTT2 約 49 萬筆，數十秒）：
bin/person.ctl import-regmaild emaildb.db
# 4. 停掉 regmaild，從 crontab、開機腳本拿掉；emaildb.db 可以留著備查。
# 5.（選用）補回被註冊單清成 x 的聯絡信箱：先 -n 看數量，再實際執行；
#    可以加上舊的 .PASSWDS 備份（新的在前），找同一個帳號（userid 與註冊時間）當時的信箱。
bin/person.ctl restore-emails -n
bin/person.ctl restore-emails [PASSWDS.NEW ...]
```

> - 相似 ID：規則和 regmaild 一樣（0/O/o、1/I/i/L/l、5/S/s、2/Z/z，不分大小寫），但也比對已刪除
>   帳號用過的名字，即時生效；改 ID 也一樣（下一則起站長可以確認後照改）。
> - 認證紀錄以 person ID 記，改 ID 不用再同步。站長的認證資料查詢、依信箱搜尋改用 C 寫，
>   每個站都有；`/recover`（`USE_VERIFYDB_ACCOUNT_RECOVERY`）與 SMS 認證仍要 `USE_MBBSD_CXX`。
> - 匯入時對不到帳號的資料（升級前就已刪除或清掉的帳號，或 ID 被別人重新註冊而分不出來）：直接略過，
>   信箱釋出（舊 regmaild 本來就不理會這些）。
> - restore-emails 只補 email 是 `x` 或空白的帳號，不覆蓋現有信箱、不拿別人的信箱。PTT1 約 36.5 萬、
>   PTT2 約 14 萬個帳號是 `x` 或空白；PTT2 最近 30 天上站而沒有信箱的 2,865 人中，約兩成可以從
>   emaildb、verifydb 補回。

---
## feat(person): Limit the accounts of an email

**person: 一個信箱可驗證的帳號數由站方設定（預設 1），被刪帳號的信箱封鎖**

- 註冊時驗證的信箱、之後改的聯絡信箱、信箱自動認證用的信箱、站長改的信箱，都永久記進 person.svc
  （正規化：轉小寫；Gmail 去掉 `.` 和 `+` 之後的部分）。一個信箱最多給 `etc/person.svc.conf`
  的 `email-max-accounts` 個帳號驗證（預設 1；想和舊 emaildb 一樣可設 5）；已經驗證過的帳號
  可以一直用，滿了之後新帳號不能再用。
- 帳號被刪除時，它驗證過的信箱都進入禁用名單：不能再給任何新帳號驗證（其他已驗證過的帳號照舊）。
- 升級後 person.svc 第一次啟動時會自動讀一次所有帳號的信箱（約 200 萬個帳號要數十秒）：
  同一個信箱有好幾個帳號的話，照舊都能留著，但新帳號不能再用。
- 啟動後把 `etc/banemail` 的 `A` 行匯入一次（之後刪帳號時不用再寫 banemail，被刪帳號的
  信箱本來就不能再用；違規「砍 id」也不再自動加 `A` 行）：
  ```bash
  bin/person.ctl block-emails etc/banemail
  ```
- 查詢：`person.ctl email <信箱>` 列出所有曾經驗證過這個信箱的帳號（含之後改掉信箱的、已刪除的，
  標示是否仍是聯絡信箱、是否被封鎖）；`person.ctl history <userid>` 列出帳號驗證過的信箱。
- 站長「從備份救回」帳號時，備份裡沒有信箱（例如舊的 `x`）或信箱已不能給這個帳號用
  （被封鎖、已滿）的話，保留目前的聯絡信箱。

---
## feat(person): Keep accounts and names for good

**person: 帳號不再過期，ID 永不再給別人；person SHM 大小由站長設定**

- 帳號不會再因為久沒上站而被刪：`util/reaper` 拿掉了，crontab 裡有 `bin/reaper` 的話
  刪掉；註冊時也不再清過期帳號、不再「此代號還有 N 天才過期」。`KEEP_DAYS_REGGED`、
  `KEEP_DAYS_UNREGGED` 和 `site_get_keep_days()` 都拿掉了，站台自己的 override
  （例如 `mbbsd/site/register.c`）要一起刪掉。`PERM_XEMPT` 不再有作用。
- userid 用過就不再給別的帳號，帳號被刪掉也一樣（改 ID 改回自己用過的可以）。這是從
  person.db 的名字記錄（`'H'`）判斷：升級前就已經沒人用的 ID 不受影響。
- 刪帳號時 person.svc 會記下方式、站長和理由；`person.ctl history <userid>` 可以查。
- person SHM 的大小是 `etc/person.svc.conf` 的 `shm-capacity`（0：`MAX_USERS`），不會
  自己變大。用到 90% 時 log 和 `person.ctl metrics` 會提醒，下次重開前調大即可；SHM
  滿了就不能註冊；帳號比它多時 person.svc 不會啟動，log 會說要設多少。

---
## feat(person): Keep accounts in person.svc

**person: 帳號由 person.svc 保存，以不重用的 person ID 認人（必要服務）**

帳號改由 person.svc（`bof/service/person`，Pebble，`$BBSHOME/db/person.db/`）保存，每個站都要跑。
它配發 person ID（Lemmy 的 person.id，永不重用），全站程式、SHM、各 service 和 bof 都改用
person ID 認人，不再有 usernum（`.PASSWDS` 的 slot）。註冊、刪除、改 ID、改密碼、P 幣、
計數、權限、role、2FA、註冊資料、個人設定都經過它，讀帳號也向它要；它沒回應就做不了，
也不能登入。`.PASSWDS` 不再寫入，person.svc 只在第一次啟動時把它匯入一次。

這次要一次升級：程式、SHM、資料格式都變了，新舊程式不能混用。

```bash
# 0. 帳號清理：person.svc 第一次匯入時不轉入下列帳號，ID 與 email 都釋出（帳號不再過期，
#    這是最後一次清理），名單寫在 db/person.db/legacy_slots.pruned：
#    - 未認證、30 天以上沒上站（-import-prune-unreg-days）或沒有 email 的；
#    - 已認證、沒有 email（regmaild 的 emaildb.db 也查不到）、照 PTT 的保留天數已過期的
#      （120 天；登入超過 730 天的，多 5 天加 1 天，最多 730 天）。
#    站長、PERM_XEMPT、guest、違規、註冊單還在等審核（reg.wait）的都保留。
#    量：PTT1 約 76 萬、PTT2 約 14 萬個帳號。要全部轉入就加 -import-prune=false。
#    emaildb.db 留在 $BBSHOME（之後 person.ctl import-regmaild 也要讀）。

# 1. 編好全部的新程式（含 daemon/logind、daemon/angelbeats、各 service、
#    service-private 的服務，例如 uquery），先不要安裝。
make -C upgrade convert_persons purge_pruned

# 2. 停站：mbbsd、logind、所有 service、crontab 裡的 util 都停掉。
#    刪掉舊的 SHM（SysV 舊站用 ipcrm；POSIX SHM 刪 /dev/shm 下的 bbs_*）。

# 3. 安裝全部新程式（各 service 的 make install 會補上缺的 etc/*.svc.conf）。

# 4. 建 SHM 並啟動服務；person.svc 第一個啟動，先把 .PASSWDS 的帳號全部匯入一次
#    （配 person ID，舊的先；200 萬帳號約 5 分鐘，匯入完才開始服務），寫下每個 slot
#    當時是誰（db/person.db/legacy_slots，約 16 MB），之後不再讀 .PASSWDS。
bin/shmctl init
grep IMPORT log/person.svc.log      # 帳號數對、problems 0 才繼續
# 有帳號匯入失敗時 person.svc 不會啟動，失敗的帳號列在 db/person.db/legacy_slots.problems；
# 確認後可加 -import-force 照匯。person.db 已有帳號卻找不到 .PASSWDS 時也一樣拒絕。

# 5. 停站中的轉換（幾分鐘；留下 $BBSHOME/.persons_converted，不會跑第二次）：
#    .BRD 的版主、每個看板 .DIR 裡匿名文的作者、log/angel_state.txt、
#    家目錄的 justify.reject，都從 slot 換成 person ID。
#    person.svc 還沒匯入完就跑會報錯，不留 marker。
cp .BRD .BRD.before-persons
upgrade/convert_persons -n && upgrade/convert_persons
# poll.svc（認出舊資料庫會拒絕啟動；沒有 legacy_slots 或一筆都解不出來時 poll.ctl
# 會拒絕，要 -force 才照轉）：
bin/poll.ctl upgrade -dry-run && bin/poll.ctl upgrade && bin/poll.svc

# 6. 開站。

# 7. 開站後的線上轉換（可停可續）：
bin/nest.ctl upgrade-persons start          # nest.svc 的舊紀錄，數小時，見 bof/service/nest/README.md
bin/nest.ctl upgrade-persons status
# 被略過的帳號：家目錄搬到 purged/home/<id>.pruned，清掉各服務的資料（數小時，-s 可續跑）
upgrade/purge_pruned && upgrade/purge_pruned -w
```

> - **SHM**：拿掉 user hash（`userid[]`、`hash_head`、`next_in_hash`）和 `money[]`，找帳號、
>   列帳號用 person SHM，P 幣向 person.svc 要；`uhash_loader` 和 `writemoney` 刪掉了，
>   `shmctl init` 自己建 SHM 並先啟動 person.svc。utmp 改以 person ID 認人（`person_id`、
>   `destperson`/`destmode`），`utmp_user` 的 hash 跟 `USHM_SIZE` 成比例。SHM 的版本與
>   大小都變了，舊程式的 SHM 新程式不會 attach。
> - **utmp SHM**：線上使用者（`uinfo[]`、`utmp_user` 等）搬出 SHM，改放在 utmp.svc 啟動時
>   建立的 POSIX SHM（`/dev/shm` 下的 `UTMP_SHM_NAME`，即 SHM 名稱加 `_utmp`）；SHM 本身
>   只剩約 8 MB。PTT 設定（`MAX_ACTIVE` 175000）下 utmp SHM 約 235 MB（每個 session 約 1.3
>   KB，以前的 `userinfo_t` 是 3480 bytes），`/dev/shm` 要留這些空間（`CONFIG_HUGEPAGES`
>   時在 hugetlbfs）。`shmctl init` 依序啟動 person.svc、utmp.svc 再啟動其他服務。
>   person.svc、utmp.svc 重啟時原地重用相容的 SHM（線上的人不斷線），只有容量或版本
>   改變才建新的；`shmctl reset` 讓 utmp SHM 退役並移除（線上的人斷線），由重啟的
>   utmp.svc 建新的。utmp.svc 或 person.svc 沒在跑時 mbbsd 不讓人登入（`mbbsd -d`
>   啟動時最多等它們 30 秒，等不到就結束）。聊天訊息和新信、權限改變的通知只經 ipc.svc
>   交付，ipc.svc 一定要跑。
> - **person SHM**：person.svc 另外建一份唯讀的 person SHM（`/dev/shm` 下的
>   `PERSON_SHM_NAME`，每個帳號 64 bytes，200 萬帳號約 160 MB），`/dev/shm` 要留這些空間。
>   要 2 MB 頁的話開 `CONFIG_HUGEPAGES`（見 `docs/INSTALL.md`）或把 `/dev/shm` 掛成
>   `huge=advise`。person 和 utmp SHM 的 header 記著 layout，不符（例如舊程式建的）
>   或上次寫到一半當掉時不重用，由 person.svc、utmp.svc 重建。
> - **移除 SysV SHM**：一律使用 POSIX SHM（不再支援 `SHM_KEY` 與 `USE_POSIX_SHM` 切換）；
>   強制大頁開關改名為 `CONFIG_HUGEPAGES`（舊的 `USE_HUGETLB` 仍相容）。
> - **`.PASSWDS`**：留著不動，可以當最後的備份。帳號沒有 slot 了，註冊上限是 `MAX_USERS`
>   個帳號。`util/backpasswd.sh` 改用 `bin/showuser --dump` 從 person.svc 匯出每日備份
>   （`PASSWDS.NEW*`，給站長的「從備份救回」用）。`userec_t` 的 `_unused1` 改成
>   `person_id`，匯入時一律覆寫（以前放過「習慣 2」）。
> - **person.db**：分成 `core/`（帳號，要備份）和 `sessions/`（web 登入，不備份）。刪除帳號
>   時，person.svc 交回的資料存成 purged home 裡的 `person.json`（權限 600，含密碼雜湊與
>   email）；帳號刪除後仍留著它的 person（ID、名稱），舊文章才對得到人。
> - **備份**：`etc/person.svc.conf` 加上 `[backup]`（見 `sample/etc/person.svc.conf`），
>   crontab 加 `40 4 * * *  bin/person.ctl daily-backup`：每天備份 `core/`（連同
>   `legacy_slots`，不含 `sessions/`）到 `dest`，`util/dailybackup.sh` 每月封存一份。
> - **工具**：要用帳號的 util（`showuser`、`check_moderators`、`deluserfile`、
>   `lottery` 等）在 person SHM 沒建好或 person.svc 不回應時直接結束（exit 1），像以前
>   attach SHM 失敗一樣，不會把查不到當成帳號已刪。
> - **登入**：logind 和 mbbsd 由 person.svc 檢查密碼與 2FA，telnet 和 web 的失敗一起算，
>   連續 10 次鎖 15 分鐘；改密碼、改 2FA 會登出該帳號所有 web 登入。註冊有上限：每日
>   250、每小時 60、同一 IP 每日 10（`etc/person.svc.conf`）。2FA 的金鑰和救援碼也由
>   person.svc 保存，第一次用到時從家目錄的 `.otpauth` 匯入。
> - **P 幣**：person.svc 只存餘額，轉帳記錄仍在 `etc/money`。劣文和扣稿酬、紅包都在同一筆
>   交易。
> - **舊資料裡用 slot 指的帳號**在停站時一次轉換（`upgrade/convert_persons`，用匯入時寫下的
>   `legacy_slots`），程式只認新格式：`.BRD` 版主與匿名文 `anon_uid` 存 `PERSON_TAG`
>   加 person ID，`justify.reject` 寫 `#P...`，angel 狀態檔是版本 3，nest.svc 存
>   `model.PersonOf`。量：dev 上 1.8 萬個看板的 `.DIR` 共約 6 GB（4870 萬篇），讀一遍、
>   只改匿名文，幾分鐘內；其他都更小。版主帳號已刪除的拿掉；匿名文作者查不到的（發文後
>   slot 換了人）改成 0，照樣是匿名文，只是沒人能改刪。只有 nest.svc 量太大，邊上線邊轉；
>   它轉完以前要留著 `legacy_slots` 和 `legacy_slots.history`（slot 被重用前的舊主人；
>   nest.svc、`poll.ctl upgrade`、`convert_persons` 讀它們，person.svc 不再查
>   舊 slot）。
> - **匿名文**不再顯示「匿名管理編號」，`etc/anonid.key` 可以刪掉；作者仍可修改、刪除。
> - **nest.svc** 以 person.svc 的 person ID 認人（`etc/nest.svc.conf` 的 `person_svc`，
>   預設 `~/run/person.svc.sock`；原本 nest 自己編號的 person 會清掉重建）。轉換完成前，
>   nest.svc 讀到舊紀錄會當成 person ID（一人一票、改刪自己的舊推文、版主都照常）。
>   PTT 規模估計要 5 到 8 小時以上，可用 `stop`、`start` 只在離峰跑。
> - **投票**：poll.svc 的資料改存 person ID，舊帳號（`legacy_slots` 查不到的）保留原值，
>   開票報告顯示 `?`。
> - **聊天室**：mbbsd 登入 xchatd 時送 person ID，`xchatd` 照它向 person.svc 讀帳號
>   （不讀 `.PASSWDS`）；person.svc 慢或不在時改用 person SHM（暱稱等暫時空白）。
> - **開發者**：程式裡代表帳號的值都是 person ID（`searchuser()`、`getuser()`、
>   `passwd_query()`、`moneyof()`、`purge_user_account()`、mbbsd 的 `usernum` 等），
>   `passwd_apply()` 依 person ID 順序走；`passwd_update()`、`passwd_lock()`、
>   `dosearchuser()`、`setuserid()` 都拿掉了。bof 的 `bbs_local_user` 低 32 bit 是
>   person ID。

---
## feat(register): Split the email lists as Discourse

**register: `etc/whitemail`、`etc/banemail` 改成 `etc/email/contact` 與 `etc/email/auto_approve`**

信箱規則改成兩個檔（名稱照 Discourse），各有 `[allowed]` 與 `[blocked]` 兩段，規則語法不變（`A` 整個信箱、
`D` 網域與子網域、`S` 只有這個網域、`P` 部分字串、`%` 全部）；符合 `[allowed]` 且不符合 `[blocked]` 才算：

- `etc/email/contact`：可以當聯絡信箱的（沒有 `[allowed]` 規則就是全部可以）。
- `etc/email/auto_approve`：用來註冊或改聯絡信箱時直接通過認證（justify=email）的（沒有 `[allowed]` 規則
  就是都不行）。也要能當聯絡信箱。

由 register.svc 讀（改了不用重啟），mbbsd 向它問。沒有檔案時當作空的：全部可以當聯絡信箱、沒有人自動通過。
程式不會自己轉換，請在重啟 register.svc 之前手動做：whitemail 成為 `email/auto_approve` 的 `[allowed]`，
banemail 成為它的 `[blocked]`，`email/contact` 用預設的全部可以。這和以前的行為一樣：banemail 只讓白名單裡的
信箱不能拿來認證，從來不擋聯絡信箱。

```bash
cd $BBSHOME
make -C ~/pttbbs/sample install   # 裝上預設的 etc/email/contact、auto_approve（站上已有的不會蓋掉）
# 照舊名單寫 auto_approve（whitemail 裡只寫 % 的一行表示所有信箱都自動通過，不要的話先拿掉）：
{ echo '[allowed]'; grep '^[ADSP%]' etc/whitemail
  echo; echo '[blocked]'; grep '^[ADSP%]' etc/banemail; } > etc/email/auto_approve
bin/register.ctl restart
bin/register.ctl policy someone@gmail.com     # 抽查：contact true，auto_approve 照舊名單
```

> - 舊 mbbsd 還在跑時會直接讀 `etc/whitemail`、`etc/banemail`，舊 mbbsd 都結束前請留著；新程式不再讀取。
>   `etc/whitemail.notice` 改名為 `etc/email/auto_approve.notice`（舊名仍可用）。
> - 拋棄式網域、沒有 MX 的網域已經另外擋掉，不用寫進這兩個檔。
> - 要完全不接受某些網域（連聯絡信箱都不行），寫進 `email/contact` 的 `[blocked]`。

---
## feat(register): Mail no code to domains without MX

**register: 網域沒有 MX 紀錄的信箱不寄認證碼**

register.svc 寄認證碼前先查信箱網域的 MX 紀錄：沒有 MX（或是 null MX，表示不收信）的就不寄，新填的信箱
會請使用者重新輸入，帳號原本的信箱視同沒有信箱（同拋棄式信箱）。打錯字、早已停用的網域寄過去只會退信
或寄進垃圾信陷阱（spam trap），讓站方的寄信 IP 被 Spamhaus 等名單封鎖。查詢逾時或 DNS 出錯時照寄，
不會因為 DNS 故障就擋掉所有人；結果快取（有 MX 1 小時、沒有 10 分鐘）。

```bash
bin/register.ctl restart
```

> - 關掉：`etc/register.svc.conf` 設 `require-mx = false`。指定 DNS 伺服器：`dns = 127.0.0.1:53`。
> - 只查 MX，不接受只有 A 紀錄的網域（RFC 5321 允許，但現在正常收信的網域都有 MX）。

---
## feat(register): Refuse disposable email domains

**register: 拋棄式（臨時）信箱不能當聯絡信箱，清單每天自動更新**

register.svc 不再寄認證碼到拋棄式網域：新填的信箱會被拒絕（請使用者改用長期使用的信箱）；帳號原本的
聯絡信箱若是拋棄式的，視同沒有信箱（改信箱時不必先確認它）。清單是
`etc/disposable_domains`，由 `register.ctl update-disposable` 從公開清單更新，加上站方自己的
`etc/disposable_domains.local`，扣掉 `etc/disposable_domains.allow`；register.svc 會自動讀新的檔案。

```bash
echo example-trash.com >> etc/disposable_domains.local   # 公開清單沒有、站上看到的網域
bin/register.ctl update-disposable               # 之後放進 crontab（見 sample/crontab），每天一次
```

> - 下載的清單比現有的小一半以上時不會覆蓋（可能是下載壞了），要 `-force` 才會。
> - 公開清單預設是 disposable/disposable-email-domains（每天從多個來源彙整，約 11 萬個網域，含這次被盜帳號用的
>   nowni.com、nezid.com；不含轉寄信箱服務）；可以用 `-url` 指定其他清單（可多個）。擋錯的網域寫進
>   `etc/disposable_domains.allow`。

---
## feat(register): Confirm the old email first

**register: 沒有 2FA 的帳號改聯絡信箱時，要先用原本的信箱收認證碼**

在「個人資料」改聯絡信箱時，沒設定 2FA 的帳號輸入密碼後，還要輸入寄到目前聯絡信箱的認證碼，才能填新的
信箱；有 2FA 的帳號照舊（密碼加 2FA 驗證碼）。沒有聯絡信箱的帳號、登入時被要求補信箱的流程都不需要
這一步。

> - 原本的信箱已經收不到信的人，要請站長在帳號管理裡直接改。
> - 註冊選單的「信箱認證」若填的信箱和目前的聯絡信箱不同，也要先確認原本的信箱。

---
## feat(register): Add register.svc for email codes

**register: email 認證碼改由 register.svc 寄送與檢查（必要服務）**

新的 register.svc（`bof/service/register`）負責寄出與檢查 email 認證碼（註冊、改聯絡信箱、信箱認證），
mbbsd 不再自己產生；同一個信箱、同一個 IP 的寄送次數與錯誤次數跨連線計算，web 之後也走同一套。

```bash
make -C service install      # 也會裝上 register.svc，並補上 etc/register.svc.conf
bin/shmctl init              # 在 mailer.svc 之後啟動 register.svc（已開站的話直接跑 bin/register.svc）
```

> - register.svc 沒在跑時無法註冊、改聯絡信箱、做信箱認證（登入不受影響）。
> - 預設：一組認證碼 1 小時有效、最多寄 5 次、錯 10 次作廢；同一個信箱每小時 6 封、同一個 IP
>   每小時 30 封（`etc/register.svc.conf`）。
> - 認證碼只放在記憶體：重啟 register.svc 時，正在輸入認證碼的人要重新操作。
> - 認證信照舊用 `etc/registermail`，標題帶 `BBSENAME` 和認證碼，經 mailer.svc 寄出。

---
## feat(register): Verify an email at sign-up

**register: 註冊一定要驗證信箱，`userec.email` 一律是聯絡信箱**

註冊時一定要輸入信箱，並輸入寄到那裡的認證碼（和一般網站一樣）：沒被封鎖的信箱都能當聯絡信箱
（忘記密碼、通知用），在白名單內的信箱同時完成認證。`CONFIG_REQUIRE_VERIFY_EMAIL_AT_REGISTER`、
`CONFIG_ALLOW_REGISTER_WITH_ONLY_CONTACT_EMAIL`、`CONFIG_USEREC_EMAIL_IS_CONTACT` 拿掉了，固定是
三個都開的行為（PTT1 原本的設定），`pttbbs.conf` 裡的這幾行可以刪掉。認證碼經 mailer.svc 寄出。

> - 原本沒開的站：新註冊要先驗證信箱；`userec.email` 裡原本的認證信箱改當聯絡信箱
>   （`/recover` 會用它）。
> - 沒有聯絡信箱的帳號上站時一定要先設定好才能進站（PTT1 原本的行為），所有站都一樣，
>   沒有開關。新註冊一律要驗證信箱。
> - 註冊時不再拒絕免費信箱；要所有人都另外認證，把白名單清空即可。
> - 站長在認證資料庫 (verifydb) 改信箱時不再改 `userec.email`。
> - 信箱不再用 `x` 表示「沒有」：送出、通過註冊單都不再把聯絡信箱清成 `x`，輸入信箱時打 `x`
>   也只是格式不對。以前被清成 `x` 的帳號當作沒有聯絡信箱（上站時照上一條處理）。

---
## fix(sample): Keep the etc files a site has

**sample: `make -C sample install` 只補站上沒有的 etc 檔案**

安裝範本時，站上已經有的 etc 檔案（不論改過沒有）都保留，只補缺的檔案。以前第二次安裝會在
`.installed` 那一步出錯停下，新站第一次安裝也會因為清單裡已刪掉的 `board.help` 失敗。

> - 範本之後有更新時不會自動蓋掉站上的檔案，要用新版請手動複製。
> - 現在也會裝上 `etc/recovermail`（站上沒有時）。

---
## feat(mailbox): Speak UTF-8

**mailbox.svc 的協定改成 UTF-8，要和 mbbsd、工具、mailer.svc 一起換**

mailbox.svc 的指令與回覆（`CREATE_PRIVATE_MESSAGE`、`EDIT_PRIVATE_MESSAGE`、
`GET_PRIVATE_MESSAGE`、各種回傳的紀錄）改成 UTF-8，和 nest.svc 一樣；轉換改由 C
client（`common/bbs/mailbox.c`）做。`CREATE_PRIVATE_MESSAGE_UTF8` 已移除。資料庫與
home 底下的檔案格式不變，不用轉換。

> - 新舊版的 mailbox.svc 與 mbbsd、`mailbox.ctl`、mailer.svc 及其他連 libcmbbs 的
>   工具互不相容：請關站後一起換上新版再開站。
> - 不是 Big5-UAO 文字的位元組不會遺失，改以 escape 存入，mailbox.svc 的 log 會記下
>   是哪一封信的哪個欄位。

---
## feat(gem): Speak UTF-8

**gem.svc 的協定改成 UTF-8，要和 mbbsd、工具一起換**

gem.svc 的指令與回覆（`ADD`、`SET_HEADER`、`PUT`、`COPY`/`MOVE`、`GET`、`LIST`、
`ENTRY` 的紀錄）改成 UTF-8，和 nest.svc、mailbox.svc 一樣；轉換改由 C client
（`common/bbs/gem.c`）做，mbbsd 的 `gem_entry_t` 不變。`RENDER`、`INDEX`、
`GET_CACHED` 仍是站台的編碼。db 不用轉換。

> - 新舊版的 gem.svc 與 mbbsd、`gem.ctl` 及其他連 libcmbbs 的工具互不相容：請關站後
>   一起換上新版再開站。

---
## feat(chat): Merge talk into chat messages

**chat: 水球改叫聊天訊息 (chatmsg)，ipc.svc、content.svc 與 mbbsd 要一起更新**

水球在程式與協定裡改名為 chatmsg：ipc.svc 的 IPC 名稱、`ipc.ctl chatmsg`（原本的
`ipc.ctl wmsg`），以及送給 content.svc 的內容種類 `"chatmsg"`（原本是 `"wmsg"`）。
聊天 (talk) 也不再走呼叫與 socket，只是打開聊天訊息視窗，所以舊版 mbbsd 的 talk 呼叫
不再有人回應。IPC 編號、payload、SHM 與 `.PASSWDS` 的版面都沒變，但請整個關站，
同時換上新的 mbbsd、ipc.svc 與 content.svc（service-private），不要和舊版 mbbsd 混跑：

```bash
make -C bof/service/ipc install && make -C service-private/content install
# etc/content/board_rules 裡種類寫 wmsg 的規則改成 chatmsg（舊的不會再符合任何內容）
sed -i 's/^wmsg\([[:space:]]\)/chatmsg\1/' ~bbs/etc/content/board_rules
```
> - 使用者的水球紀錄檔 `writelog` 檔名不變。
> - utmp 的 mode 26 改名為「聊天訊息」（`CHATMSG`，原本的 `TALK`）。

---
## feat(ipc): Send alerts through ipc.svc

**mbbsd: 新信、權限改變的通知改經 ipc.svc 送達**

寄信、站長改權限等原本直接改所有 session 的 `userinfo_t.alerts`；現在經 ipc.svc 送一個
alert 水球（`ipc_alert_send()`），各 mbbsd 自己記，`alerts` 改名為 `deprecated_alerts`，
之後清理 SHM 時再拿掉。SHM 大小與佈局不變，不用重建 SHM。ipc.svc 一定要跑，否則線上的人
要等自己讀信才看到新信。舊的 mbbsd 看不懂新程式送的通知（可能顯示成空的水球）；service（例如
mailbox、bbs）、util 和 mbbsd 請一起換。

---
## refactor(utmp): Keep talk handshake out of utmp

**mbbsd: talk、下棋呼叫的狀態不再寫進對方的 `userinfo_t`**

呼叫方原本把種類、先後手、對手 ID 寫進被呼叫者的 utmp 欄位（`sig`、`turn`、`mateid`、
`destuslot`），這些 ipc.svc 的 talk 請求本來就有；現在各 mbbsd 自己記，那幾個欄位和沒人
讀的 `sockaddr`、`sockactive` 改名為 `deprecated_*`，之後清理 SHM 時再拿掉。SHM 大小與
佈局不變，不用重建 SHM，但新舊 mbbsd 互相呼叫下棋時先後手會錯，請一次換掉所有 mbbsd。

---
## refactor(utmp): Split water ball state from chatid

**mbbsd: 水球、回應呼叫的狀態改放 `userinfo_t.wbstate`**

`userinfo_t` 原本借用 `chatid[0]`（1、2、3）表示回應呼叫、中水球、寫水球，`in_chat`
表示在聊天室；現在狀態放在原本 `in_chat` 位置的 `wbstate`，`chatid` 只放文字。SHM
大小與佈局不變，不用重建 SHM，但新舊 mbbsd 會看錯彼此的狀態（使用者列表、忙碌判斷），
請一次換掉所有 mbbsd。

---
## feat(gem): Keep text in UTF-8 as fields

**gem.svc: 精華區改存 UTF-8，項目存成欄位，要升級 db**

gem.svc 的 db 改成一律存 UTF-8（標題、作者、內文；一字雙色是 SGR 66），每個項目存成
`fileheader_t` 的各個欄位（不再存 128 bytes 原樣），`.DIR` 用到時再組出來
（`gem.ctl render`、`gem.ctl export`）。跟 mbbsd 之間照舊用站台的編碼，協定與
`common/bbs/gem.c` 都沒變（mbbsd 只多了 gem.svc 連不上時的提示）。新版 gem.svc 不開
舊的 db（layout 3），要先用新版 `gem.ctl upgrade` 轉一次。

建議轉備份的副本、升級期間把精華區鎖成唯讀（舊版 gem.svc 照跑），最後只停幾秒換上去；
指令見 `bof/service/gem/RUNBOOK.md` 的「升級到 layout 4」（也有先在副本上試的方法）。
最簡單的作法是停著直接轉：

```bash
bin/gem.ctl backup before-upgrade    # 還在跑舊版 gem.svc 時先備份
bin/gem.ctl stop                     # 確認 bin/gem.ctl ping 失敗
make -C bof/service/gem install
bin/gem.ctl upgrade                  # 中斷了就再跑一次，會接著做；最後會 verify
bin/gem.svc
```

> - 先改寫所有目錄（PTT 約 360 萬個，幾分鐘），再把 Big5 的內容轉成 UTF-8（每份內容
>   讀寫一次，約 124 GB，還沒實測，估計要好幾個小時）。停著轉的話這段期間精華區不能用
>   （mbbsd 會說暫時無法使用），站可以照開。
> - 不是 Big5-UAO 文字的 bytes（圖檔、損毀的檔案）存成 escape，送給 mbbsd 時還原成
>   原本的 bytes（輸出的 `escaped=`）；`-strip-nul` 會先清掉文字檔裡的 NUL。
> - mbbsd 送來不是站台編碼的標題、內文（例如之前 mbbsd 出錯送 UTF-8）也照收，存成
>   escape，gem.svc 的 log 會記下是哪個指令。
> - `convert`、`convert-plan` 的 `-sgr66` 拿掉了（匯入、升級時就轉好）；舊的 patch 不能
>   再用。`cache/gem/` 裡舊的快取檔不會再用到，可以在 gem.svc 停著時刪掉。
> - 失敗或 verify 有問題：照 `bof/service/gem/RUNBOOK.md` 的「整個 db 壞掉」換回
>   `before-upgrade`，再換回舊版程式。

---
## cleanup(allpost): Drop the copies in ALLPOST

**ALLPOST 一律只存紀錄（原本的 `USE_LIVE_ALLPOST`），不再複製文章內容**

ALLPOST 只記一筆紀錄，讀的時候顯示原看板的文章；不再有「每篇文章複製一份內容到
ALLPOST」的模式。`pttbbs.conf` 的 `USE_LIVE_ALLPOST` / `CONFIG_LIVE_ALLPOST` 不再
有作用，留著也沒關係。原本就有定義它的站（例如 PTT）不用做任何事。

> - 原本沒定義的站：換上新版後 ALLPOST 的新紀錄沒有內容檔；舊紀錄照樣讀得到（改顯示
>   原文），舊的副本檔在每天 crontab 清掉 ALLPOST 時就沒了。
> - 用 nest.svc 又沒定義的站：nest.svc 裡留下的 ALLPOST 舊文章不再被用到，只是佔空間。
> - ALLHIDPOST、NEWIDPOST、UnAnonymous 不變，仍是複製。

---
## feat(nest): Convert old hidden posts online

**nest.svc: 轉換舊方式鎖定（隱藏）的文章，原文改存到編輯歷史**

dbe073bd7 之前 nest.svc 鎖文只設 `locked`，原文還留在文章裡。新的 nest.svc 讀取時
（`GET_POST`、`FETCH_POST_FILE`、`dump -body`、`search-posts`）已不再給出這些原文；
換上新版 nest.svc 後請在開站時轉換一次，作法和重新鎖定一樣（原文存成一筆歷史，
編輯者記成 modlog 裡最後鎖定的人，本文換成佔位文字並重新產生看板檔案）：

```bash
make -C bof/service/nest install
# 重開 nest.svc 後（開站時跑；可以中途停止，再 start 會接著做）
nest.ctl upgrade-hidden start --dry-run   # 先列出要轉換的文章
nest.ctl upgrade-hidden start
nest.ctl upgrade-hidden status            # stop 可以暫停
```

> - 只讀 `meta.sqlite3` 的 metadata 掃過所有文章（4800 萬篇約數分鐘到十幾分鐘），
>   只有被鎖的文章才讀內容。做完再 start 會從頭重掃，重跑也安全。
> - 正在 `lock-community`（例如 restore）的看板會跳過（status 的 skipped），解鎖後再跑一次。
> - 退回舊版 nest.svc 沒問題：轉換過的文章就是新方式鎖定的格式。

---
## 2026-12-13: [cleanup(poll): Drop file polls and CONFIG_POLL_SVC](https://github.com/ptt/pttbbs/commit/c6db5f488a08e0c830c087245666baac87f15b0f)

**poll: 拿掉檔案投票與 `CONFIG_POLL_SVC`，投票一律存在 poll.svc**

看板投票只剩 poll.svc（`bof/service/poll`）一種：`mbbsd` 不再讀寫看板目錄裡的投票檔，
登入時也不再開票。`CONFIG_POLL_SVC` 拿掉了，`pttbbs.conf` 裡還有的話會被忽略。
更新前請確認 poll.svc 在執行（`shmctl init` 會啟動它）且裝了 `bin/pollreport`；
poll.svc 停掉時，看板上看不到也開不了投票。

可以跟舊版程式同時跑（SHM、`.BRD` 與 poll.svc 協定都沒變）。看板目錄裡留下的舊投票檔
（`controlN`、`descN`、`ballotsN`、`flagsN`、`commentsN`、`limitedN`、`limitsN`、
`vtitleN`、`vlockN`、`vlogsN`、`logconfN`、`skipsN`）和 `$BBSHOME/.polling` 都可以刪掉：

```bash
cd ~bbs && find boards -regextype posix-extended -regex \
  '.*/(control|desc|ballots|flags|comments|limited|limits|vtitle|vlock|vlogs|logconf|skips)[0-9]+(\.new[0-9]+)?' \
  -print    # 確認後把 -print 換成 -delete
```

> - `results`（R 看的歷次開票結果）和 `can_vote`（私人投票名單）還在用，不要刪。

---
## 2026-12-13: [cleanup(lottery): Drop old header and lock guards](https://github.com/ptt/pttbbs/commit/98b7935daf75c0dae0b79f52dc5c7cecb72ce13d)

**lottery: `ticket.items` 第一行一定要有三個欄位**

看板樂透的 `ticket.items` 第一行（`價格 代號 截止時間`）少於三個欄位的，現在會被當成
設定有誤，不能投注也不能開獎。更新前請先確認每個進行中的樂透都已是三個欄位，例如：

```bash
cd ~bbs && awk 'FNR==1 && NF<3 {print FILENAME}' boards/*/*/ticket.items
```

有印出的就把第一行補成三個欄位（沒有截止時間的話，截止時間寫 `0`）。

---
## 2026-12-13: [cleanup(readmark): Drop .brc3 import and merge](https://github.com/ptt/pttbbs/commit/bbe69838c4559e025422e01c5abbc6cd184477dd)

**readmark: 拿掉 `.brc3` 的合併與 `readmark.ctl import-brc3`**

readmark.svc 上站時不再合併 `.brc3`，`readmark.ctl import-brc3` 和
`extract-backup -o`（寫出沒人讀的 `.readmark`）也拿掉了。還沒跑過
`import-brc3 -all` 的站，請先用舊版的 `readmark.ctl` 跑完再更新。

> - 現在可以刪掉 `home/<c>/<id>/.brc3` 和 `brcstore/`。
> - `etc/ziphome.exclude` 已經沒人讀，也可以刪掉。

---
## 2026-12-11: [feat(nest): Import a board's modlog again](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)

**nest.svc: 重新匯入看板管理紀錄，禁言紀錄有被禁言者與到期時間**

nest.svc 的 modlog 裡，禁言紀錄（`mod_ban_from_community`）現在會記被禁言者與到期
時間 `expires`；從 `modlog.audit` 匯入的舊紀錄也會從動作文字（「暫停發言: ID N天」
「開放發言: ID 原剩N天」）補上。已經匯入過的站，或是在
`migrate_muted_history_to_modlog.py`、`convert_modlog_audit_mutes.py` 之前就跑了
`import-moderation` 的站（每板只匯入一次，0 筆也算），請整個重新匯入：

```bash
make -C bof/service/nest install
# 重開 nest.svc 後（可以在開站時跑，重跑也安全）
nest.ctl import-moderation --all --reset
```

> - 依 `modlog.audit` 重建每板的 modlog：nest.svc 已有的紀錄（比對稽核內文）保留它
>   知道的欄位（種類、文章、執行者帳號），檔案裡沒有的也保留，全部依時間重新編號。
> - 到期時間：還在禁言中、且是這筆紀錄設的，用禁言資料的；其他用紀錄時間加天數，
>   舊紀錄只記到分鐘，最多差不到一分鐘。reports 不受影響。

---
## 2026-12-11: [feat(xchatd): Trust mbbsd and drop SHM](https://github.com/ptt/pttbbs/commit/35adaedc875e73193e1652bc767257286de15d91)

**xchatd: 改聽 UNIX socket，不再用 SHM**

`xchatd` 預設改聽 `$BBSHOME/run/xchatd.sock`（`XCHATD_ADDR`，權限只限 BBS 帳號），
不再開 TCP 3838；ipc.svc 的聊天室 bridge 也改連這個 socket。登入格式改成
`/! userid chatid uid`，`xchatd` 直接信任 mbbsd，照 uid 讀 `.PASSWDS`，不再需要 SHM。

```bash
make -C util install && make -C mbbsd install && make -C bof/service/ipc install
# 關掉舊的 xchatd，重開 ipc.svc 與所有 mbbsd（xchatd 會由 ipc.svc 自動帶起）
```

> - `pttbbs.conf` 若自訂了 `XCHATD_ADDR` 為 TCP 位址，請改成 socket 路徑或拿掉。
> - 不在聊天室裡的人，`/ignore`、`/ban` 只檢查 ID 格式，不再確認帳號存在；
>   `/nick` 也只擋聊天室裡其他人的 ID。

---
## 2026-12-11: [build: Keep objects in .obj, track header deps](https://github.com/ptt/pttbbs/commit/8c8157f187233d179158930657f0e6b98e4c6c86)

**build: `.o` 改放 `.obj/`，改了 header 會重新編譯用到它的程式（`-MMD -MP`）**

C 程式的 `.o` 不再跟 `.c` 放在一起，改放各目錄的 `.obj/`（例如 `mbbsd/.obj/board.o`，
`util/.obj/util_var.o`）；util 和 upgrade 的程式也先編成 `.obj/` 裡的 `.o` 再 link。
編譯時會在每個 `.o` 旁邊寫一個 `.d`，記下它讀了哪些 header，makefile 會讀進來：改了
`include/*.h`、`bof/include/*.h` 或 `pttbbs.conf`，用到的檔案都會重編。以前只看 `.c`
（mbbsd 另外看 `var.h`），像 `bof_person_t` 變大時舊的 `board.o` 沒重編，mbbsd 一進看板
列表就 crash。

更新到這版之後先整個重編一次（`make clean` 也會刪掉以前留在原始碼旁的 `.o`）：

```bash
make clean && make && make install
```

自己的 Makefile 若連結 `util/util_var.o`，要改成 `util/.obj/util_var.o`。

---
## 2026-12-10: [feat(readmark): Make readmark.svc required](https://github.com/ptt/pttbbs/commit/e0f8b7c8dce63d0f989a4c6cdea1c14851d566b8)

**readmark: 已讀記錄一定由 readmark.svc 保存（拿掉 brc 與 `CONFIG_READMARK`）**

> （註：此升級工具（`readmark.ctl import-brc3`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

mbbsd 的已讀記錄只剩 BoF 的 read marks（`bof/readmarks.c`），由 readmark.svc 保存；
`mbbsd/brc.c`（`.brc3`、`brcstore/`）、`CONFIG_READMARK`、`CONFIG_READMARK_TEST`、
`READMARK_PERCENT` 和 SHM 變數 `readmark_percent` 都拿掉了，`shmctl init` 一定會啟動
readmark.svc。`readmark.ctl export-brc3` 和 `import-brc3 -files` 也拿掉了：換過去之後
不能再退回 `.brc3`。

- 已經全部用 read marks 的站（`CONFIG_READMARK`，`readmark_percent` 100）：重新編譯安裝即可，
  `pttbbs.conf` 裡的 `CONFIG_READMARK`、`READMARK_PERCENT`、`CONFIG_READMARK_TEST` 可以刪掉
  （留著也沒作用）。
- 還有人在 brc 的站（`readmark_percent` 小於 100 或開著 `CONFIG_READMARK_TEST`）：直接換新的
  mbbsd；這些人上站時 readmark.svc 會把比上次合併還新的 `.brc3` 合併進來。
- 還沒用過 read marks 的站：先轉換，不然大家的已讀記錄會從頭開始（一年內的文章變未讀）。
  在 PTT 的規模（幾百萬個帳號的 `.brc3`）要跑上好幾個小時，所以在舊 mbbsd 還在跑時線上轉換，
  不用停站：

```bash
make -C bof/service/readmark install     # readmark.svc 和 readmark.ctl
bin/readmark.svc                     # 先啟動（之後 shmctl init 會啟動它）
bin/readmark.ctl import-brc3 -all    # 舊 mbbsd 照跑；可以重跑，會合併
# 跑完後換上新的 mbbsd
```

> - 轉換後舊 mbbsd 再寫的 `.brc3`，在那個人下次上站時由 readmark.svc 合併（比上次合併的新才合併），
>   所以換 mbbsd 前後都不會掉。小站可以停站跑完再開，幾分鐘就好。
> - `brcstore/` 不是預設位置時用 `import-brc3 -brcstore <dir>`。
> - 換上新 mbbsd、舊的連線都離站一陣子之後，`.brc3` 和 `brcstore/` 可以刪除。
> - readmark.svc 沒在跑或沒回應時，連線會把所有文章當成已讀（並告訴使用者），讀過的照樣在離站時存回去。
> - SHM 裡原本 `readmark_percent` 的位置空著不再使用，不用重建 SHM；`shmctl setglobal readmark_percent`
>   不再接受。

---
## 2026-12-11: [refactor(board): Move board links out of .BRD](https://github.com/ptt/pttbbs/commit/d1df0f75dfc05e52c145777ad955f1f875fe9210)

**board links: 看板連結改存 `.BRD.links`，不再使用 `.BRD` 的 `BRD_SYMBOLIC`**

> （註：此升級工具（`upgrade/migrate_board_links`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

看板連結不再於 `.BRD` 建立假的 `boardheader_t`（`BRD_SYMBOLIC` 與 `~` 結尾板名），改存於獨立關聯表 `$BBSHOME/.BRD.links`（每行 `<group_bid>\t<target_bid>\t<created_at>`），並於 `sort_bcache()` 時直接整合進 `SHM->bchildren`（`BCHILDREN_MAGIC` 升為 `BCH2`）。

群組長（`PERM_GROUP_LEAD`）對該群組有管理權限即可按 `L` 新增、按 `D` 刪除連結，列表中仍以 `＠` 標示連結列（且顯示真實板名、人數與未讀狀態）；看板本身的群組權限仍完全依主歸屬 `gid` 鏈決定。刪除看板或群組時會自動移除相關連結。

換新版 `mbbsd` 前請停站執行離線轉換（約 < 1 秒）：

```bash
make -C upgrade migrate_board_links
upgrade/migrate_board_links          # dry run，檢視遷移與丟棄統計
upgrade/migrate_board_links -w       # 寫出 .BRD.links 並清空舊 BRD_SYMBOLIC slot
```

轉換完成後換上新版 `mbbsd`、`boardd`、`nest.svc` 與 `util`，執行 `shmctl reloadbcache`（開了 `CONFIG_NEST` 時亦執行 `nest.ctl import-boards` 或重啟 `nest.svc`）再開站。

> - `ZLostGroup` 內的舊連結、斷鏈、指向群組的連結、同小組內冗餘連結與重複連結會在轉換時自動清除。
> - `BRD_SYMBOLIC` 與 `boardheader_t.deprecated_link_target` 均已標為停用。

---
## 2026-12-07: [feat(poll): Open new polls in poll.svc](https://github.com/ptt/pttbbs/commit/4e64d2ab184a879ecd831787a4b561618ca623b5)

**poll: 看板投票改由 poll.svc 保存（`CONFIG_POLL_SVC`，預設關閉）**

另見 [feat(poll): Post poll.svc reports with pollreport](https://github.com/ptt/pttbbs/commit/7bcbd075827cef489b0f9ad6f3257092dca41e46)

開了 `CONFIG_POLL_SVC` 之後，新的看板投票存在 poll.svc（`bof/service/poll`，SQLite，
`$BBSHOME/db/poll.db/poll.sqlite3`），每人一票由資料庫保證，到截止時間由 poll.svc
自己結算，不再等有人登入才開票。板主開投票時會在看板發一篇「[公告] 投票：標題」。
投票結束（到期或板主提早開票）時，poll.svc 會執行 `bin/pollreport` 發開票報告
（同樣是 `[馬路探子]` 的選情報導），也照舊接在看板的 `results` 前面；發不出去的
每 10 分鐘重試。

```bash
make -C bof/service/poll install     # poll.svc、poll.ctl、etc/poll.svc.conf
make -C util install              # 含 bin/pollreport
bin/poll.svc                     # 先啟動，再換開了 CONFIG_POLL_SVC 的 mbbsd
```

開了 `CONFIG_POLL_SVC` 的站，`shmctl init` 也會啟動 poll.svc（跟其他 service 一起）。

每天備份跟 readmark 一樣：`etc/poll.svc.conf` 加上 `[backup]`（見
`sample/etc/poll.svc.conf`），crontab 加 `55 4 * * *  bin/poll.ctl daily-backup`。
備份在 `db/poll.db/backup/`，複製到 `dest`（`~/backup/poll`），`bin/dailybackup.sh`
每月封存。

> - 已經開在檔案裡的投票不轉換，照舊跑到結束（最多 30 天），期間兩種並存，
>   `npolls` 兩邊一起算。舊投票都結束後才能拿掉檔案的程式。
> - poll.svc 停掉時，看板的投票清單只剩檔案裡的投票，開新投票會失敗。
> - `util/checkpolls` 只看檔案，poll.svc 有投票的看板會被它報成 npolls 太高。

---
## 2026-12-06: [refactor(bof): Hide posts with FILE_HIDE](https://github.com/ptt/pttbbs/commit/12655e0a1033d1509ad36bccf7a99471a1736425)

**鎖文改為 FILE_HIDE：原文存進歷史，不再改名成 L.* / X.***

另見 [feat(upgrade): Convert older locks to history](https://github.com/ptt/pttbbs/commit/8e76e636421f44db254fdfbcfa89027c47df2f6a)

> （註：此升級工具（`upgrade/hide_locked_posts`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

鎖文（BoF 叫隱藏，`bof_bbs_hide_post()`）不再把 `.DIR` 紀錄改名成 `L.<stamp>`、內容搬到
`X.<stamp>`，而是保留 `M.<stamp>` 並設 `FILE_HIDE`（`0x0020`，看板上原本是已經沒在用的
`FILE_BID`）。原文存成一筆歷史版本（檔案 backend 是時光膠囊，nest 是 post history，編輯者記成
鎖文的人），`M.<stamp>` 只留標頭，本文換成 `etc/locked_post`（沒有這個檔就用預設的
「※ 本文已被鎖定，無法檢視內容。」）。解鎖時把那筆歷史拉回來。AID、nest.svc、`sync-dir`
都只認 `M.*`。Lemmy 介面把隱藏的文章當成 removed；Lemmy 的 LockPost 之後另外做。

```bash
make -C upgrade hide_locked_posts
# 可先在舊 mbbsd 還在跑時（開了 nest 就先換新 nest.svc）清掉 FILE_BID 和沒內容的鎖文，
# 不動其他舊格式的鎖文：
upgrade/hide_locked_posts -k -v      # dry run，列出作者和標題
upgrade/hide_locked_posts -k -w
# 換 mbbsd 時停站：先 dry run 看數量，再 -w，換上新的 mbbsd 再開站
upgrade/hide_locked_posts
upgrade/hide_locked_posts -w
```

> - 一定要在新版 mbbsd 開站前跑：還帶著 `FILE_BID` 的舊紀錄會被當成隱藏，工具會把它們清掉。
>   已經用新方式鎖的文章（`M.*` 是佔位文字）工具會跳過，可以重跑。
> - 開了 `CONFIG_NEST` 時 nest.svc 要先換新版（`HIDE_POST_FILE` 帶執行者），工具經 BoF 寫入；
>   nest.svc 轉換舊鎖文時，歷史的編輯者記成 modlog 裡最後鎖定它的人。
> - 內容已經不見的 `L.*` 紀錄：沒開 nest 時照樣轉換（只有佔位文字），加 `-x` 則直接清掉；
>   開了 nest 時跳過，用 `nest.ctl sync-dir --prune-missing` 清（或同樣加 `-x`）。
> - 鎖文要站長或警察；板主只能解除鎖定，但可以從編輯歷史看到原文。
> - 被鎖的文章不能刪除、移除，`expire` 和批次刪除也會跳過，要先解除鎖定；它們會一直佔看板文章數。

---
## 2026-12-06: [refactor: Keep tombstones by board readers alone](https://github.com/ptt/pttbbs/commit/731ff8f075c8db26ce2b0aba68ceab4f0d38d863)

**刪文保留記錄只看 SAFE_ARTICLE_DELETE_NUSER**

`CONFIG_SAFE_ARTICLE_DELETE` 拿掉了：刪文時要不要在 `.DIR` 留下「已刪除」的記錄
（tombstone），只看看板當下的人數是否達到 `SAFE_ARTICLE_DELETE_NUSER`，預設從 2
改成 50。BoF 改文章都會比對檔名，記錄移位不會再改錯文章；留記錄是為了省 I/O
（原地改一筆，不必重寫整個 `.DIR`）、讓熱門看板的游標不跳動，以及方便顯示刪除理由。

> - `pttbbs.conf` 還有 `CONFIG_SAFE_ARTICLE_DELETE` 會編不過，請拿掉；要每篇都留記錄就設
>   `#define SAFE_ARTICLE_DELETE_NUSER 0`。
> - 以前沒開 `CONFIG_SAFE_ARTICLE_DELETE` 的站，人數達 50 的看板現在也會留記錄。
> - 板主刪文時按 R 改標題，照舊不論人數都會留。

---
## 2026-12-06: [feat(config): CONFIG_NEST turns on CONFIG_MAILBOX](https://github.com/ptt/pttbbs/commit/c32e2eba2e5c46e68dc3e53d6697922a090b9ab3)

**nest: CONFIG_NEST 一定會開啟 CONFIG_MAILBOX**

`CONFIG_NEST` 現在是全部改用服務的總開關，開了就一定也開 `CONFIG_MAILBOX`（信箱由
mailbox.svc 保管）。還沒開 `CONFIG_MAILBOX` 的站，開 `CONFIG_NEST` 之前要先照下面
"mailbox" 一節把信箱匯入 mailbox.svc；也可以只開 `CONFIG_MAILBOX`，先換信箱。

---
## 2026-12-05: [feat(svc): Keep 14 daily backups, verify 1,15](https://github.com/ptt/pttbbs/commit/2fbf7296f39d783f573664699572fc05aad877fb)

**backup: keep 預設 14、verify 預設 1,15**

`gem.ctl`、`nest.ctl`、`mailbox.ctl`、`readmark.ctl` 的 `daily-backup`，`[backup]`
沒寫時 `keep` 預設從 35 改成 14，`verify` 從 never 改成 `1,15` (每月 1 號與 15 號順便
驗證)；範例設定也跟著改。已經有 `etc/*.svc.conf` 寫了 `keep`、`verify` 的照舊；沒寫
`keep` 的，下次 daily-backup 會把 `dest` 裡超過 14 份的 `daily-*` 清掉。更早的備份靠
`bin/dailybackup.sh` 的每月封存 (`archive_months` 仍是 1)。

## 2026-12-03: [feat(nest): Copy a single engine to dest itself](https://github.com/ptt/pttbbs/commit/2a9faa3466e794dcebd573d5e4fb8c89646058d5)

**nest: 單一 engine 的 daily-backup 不再多一層 shard-0**

只有一個 engine 時，`nest.ctl daily-backup` 的 `dest` 副本從
`backup/nest/shard-0/daily-*` 改成 `backup/nest/daily-*`，跟 gem、mailbox、readmark
一樣（本機的 checkpoint `<data dir>/backup/` 本來就沒有 `shard-0`）。多個 engine 或
`cross = yes` 照舊。更新 `nest.ctl` 後，在下次 daily-backup 之前把舊的搬上來（同一個
檔案系統，hard link 與相對的 `latest` 都不受影響）：

```bash
mv backup/nest/shard-0/* backup/nest/ && rmdir backup/nest/shard-0
```

沒搬的話 daily-backup 會報錯不備份（cron 會寄信），以免整份重新複製、舊的又永遠不會
被清掉。

## 2026-12-03: [feat(svc): Point latest at good backups, archive](https://github.com/ptt/pttbbs/commit/c2f627187abc7572eb277b0a1c9c9f9d25d3f67e)

**backup: latest 與每月封存**

`gem.ctl`、`nest.ctl`、`mailbox.ctl`、`readmark.ctl` 的 `daily-backup` 成功後，會把
備份目錄（`dest` 與資料旁的 `backup/`）裡的 `latest` symlink 指到這次的備份；nest 要
每個 shard 都成功才會更新。`keep` 的預設與範例從 14 改成 35，跨過每月封存的間隔。

`bin/dailybackup.sh` 也會把 `backup/<svc>/latest` (多個 engine 的 nest 是
`shard-N/latest`) 打包成
`backup/archive/<svc>-YYYYMMDD-HHMM.tar.zst` (備份的名稱)：距離上一份封存滿
`archive_months` 個月 (預設 1，在 `bin/dailybackup.sh` 開頭調) 才做，不會自動清掉。
hard link 的備份共用同一份檔案，壞一個就全壞；封存檔跟它們不共用檔案，不受影響。
`dest` 不在 `backup/<svc>` 的話不會被封存。更新後 `make -C util install`，並把
`etc/*.svc.conf` 的 `keep` 調大。

## 2026-12-03: [feat(readmark): Add readmark.ctl daily-backup](https://github.com/ptt/pttbbs/commit/ff558a9f415bffc6d722814ca6c78933edc52e77)

**readmark: readmark.ctl daily-backup**

有開 `CONFIG_READMARK` 的站，readmark.svc 的資料庫 (`db/readmark.db/`) 也跟
mailbox、nest、gem 一樣每天備份：`readmark.svc.conf` 加上 `[backup]` (見
`sample/etc/readmark.svc.conf`)，crontab 加一行：

```bash
make -C bof/service/readmark install   # readmark.svc 也要重啟，才認得 BACKUP
bin/readmark.ctl restart
crontab -e                         # 50 4 * * *  bin/readmark.ctl daily-backup
```

checkpoint 在 `db/readmark.db/backup/`，複製到 `dest`。還原時要連 wal-dir 裡的舊 WAL
(`tmp/svc/readmark/*.log`) 一起刪掉，不然會被重放進去。

## 2026-12-03: [feat(friend): Record firstlogin in user lists](https://github.com/ptt/pttbbs/commit/806ee59169f974f24fcb38d8ef27d926d79554cd)

**userlist: 名單記錄 firstlogin，不再通知過期板友**

> （註：此升級工具（`upgrade/stamp_user_lists`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

好友、壞人、上線通知、特別名單，以及看板的可見名單 (`visable`) 與投票名單
(`can_vote`)，每筆改記成 `<userid>#<firstlogin> [描述]`。帳號過期後被別人重新註冊時，
firstlogin 對不上，舊的名單就自動不算數，所以拿掉了寄信叫板主清名單的 `util/chkhbf`。

更新 mbbsd 與 friend.svc 後，停站跑一次（需要 SHM）：

```bash
make -C upgrade stamp_user_lists
upgrade/stamp_user_lists -n -v     # 先看會移除哪些
upgrade/stamp_user_lists
```

沒有 firstlogin 的舊資料以名單檔的 mtime 判斷：帳號在名單最後修改之後才註冊的、
或帳號已不存在的，直接移除；其餘補上目前的 firstlogin。

## 2026-12-02: [build: Drop perl](https://github.com/ptt/pttbbs/commit/68d6776802a861baca5d7fa7d0652bdbfd185b3c)

**perl: 不再需要 perl**

剩下的 perl 都換掉或拿掉了：`util/dailybackup.pl` 改成 `util/dailybackup.sh`（檔名不變，不再備份已經沒有的 `man/boards`），
產生 `include/var.h` 改用 `mk/parsevar.py`；`cleandir.pl`、`bbsenv.pl`、`boardlist`
與 `LocalVars.pm` 已移除。更新後：

```bash
crontab -e                 # bin/dailybackup.pl 改成 bin/dailybackup.sh
rm -f bin/dailybackup.pl bin/LocalVars.pm bin/BBSFileHeader.pm bin/cleandir.pl bin/bbsenv.pl
```

## 2026-12-03: [feat(util): Add addadmin and drop the SYSOP account](https://github.com/ptt/pttbbs/commit/89dea59a3385ce2603a81a0a05748946e9a1aac8)

**SYSOP: 不能登入**

`CONFIG_SYSOP_ACCOUNT` 移除了：`SYSOP` 帳號不再自動得到站長權限，也不能註冊、
不能登入（這個名字保留給系統信件）。站長請用 `bin/addadmin <帳號>` 指定；還在用
`SYSOP` 管站的話，更新前先把自己的帳號設為站長。

## 2026-12-03: [feat(mbbsd): Remove sorting wmsg logs](https://github.com/ptt/pttbbs/commit/e849f8374dbb2f4be92d49d7b8b55ab1ba1b630e)

**wmsg: 移除水球整理**

水球整理（信箱裡對「熱線記錄」按 `u`，依聊天對象一人一封寄出）移除了：它原本靠 cron
跑的 `util/waterball.pl`，現在連同 mailer.svc 的 `WMSG` 一起拿掉。水球紀錄與「存入信箱」
不受影響。更新後：

```bash
crontab -e                 # 刪掉 bin/waterball.pl 那一行（如果還在）
rm -f bin/waterball.pl jobspool/water.*
```

`pttbbs.conf` 的 `CONFIG_OUTJOBSPOOL` 不再使用，可以刪掉。

## 2026-11-30: [feat(mbbsd): Read mails through the mailbox cache](https://github.com/ptt/pttbbs/commit/6ed385116a678f9d39101a7679dcd1b7f4de98f3)

**mailbox: 信件內容改由檔案快取提供，home 可以只留 .DIR**

信件檔（`home/<c>/<id>/M.*`）一封一個檔，佔的空間遠大於 mailbox.svc 的資料庫
（ptt2：檔案 92G、資料庫 25G）。信件寄出後內容不會變，所以改成跟精華區一樣：
mbbsd 讀信時向 mailbox.svc 要 `GET_PRIVATE_MESSAGE_CACHED`，由它把內容寫進
`$BBSHOME/cache/mail/<sha256>`（同樣的內容只有一份、有上限、最久沒用的先刪）。
`.DIR` 照舊由 mailbox.svc 寫在 home 裡。

升級順序（不能顛倒，舊的 mbbsd 只會讀 `M.*`）：

```bash
# 1. 更新並重啟 mailbox.svc（etc/mailbox.svc.conf 可設 file_cache_dir、file_cache_size，預設 ~/cache/mail、1G）
# 2. 更新 mbbsd 與 mailer.svc，等舊的 mbbsd 都結束
# 3. 不再寫信件檔：etc/mailbox.svc.conf 加上
#      mail_files = false
#    然後 mailbox.ctl restart
# 4. 刪掉已有的信件檔（只刪資料庫裡有內容的，.DIR 保留）
mailbox.ctl prune-files -all -j 8
```

`cache/` 可以掛成 tmpfs（重開機後會再慢慢建起來），大小要比 `file_cache_size`
大一些。

---
## 2026-11-30: [refactor(gem): Keep the gem areas only in gem.svc](https://github.com/ptt/pttbbs/commit/74023bbecba8ad1f774f9244a33050f4514440f9)

**gem: 精華區只由 gem.svc 保存 (拿掉 CONFIG_GEM)**

`CONFIG_GEM` 拿掉了：精華區一律由 gem.svc 保存，`mbbsd/announce.c` (直接讀寫 `man/`) 和
`util/mandex` 都移除了，`shmctl init` 一定會啟動 gem.svc。還在用 `man/` 的站要先匯入：

```bash
make -C bof/service/gem install         # gem.svc 和 gem.ctl
bin/gem.svc
bin/gem.ctl import-all -users       # 從 man/ 匯入看板、站台與個人信件夾的精華區
# 重新編譯並啟動
```

> - pttbbs.conf 裡的 `CONFIG_GEM` 可以刪掉 (留著也沒有作用)。
> - crontab 的 `bin/mandex` 和刪 `man/` 的那幾行改成 `bin/gem.ctl purge -days 30`
>   與 `bin/gem.ctl expire -days 5 Note SONGO` (見 `sample/crontab`)。
> - 匯入後 `man/` 不再使用；維護見 `bof/service/gem/RUNBOOK.md`。

---
## 2026-11-30: [feat(mbbsd): Use read marks with CONFIG_READMARK](https://github.com/ptt/pttbbs/commit/8b6d85bdca4e450d85f99776e95e8a9da9c0893b)

**readmark: 已讀記錄可改用 readmark.svc 的 read marks (CONFIG_READMARK)**

> （註：此升級工具（`readmark.ctl import-brc3`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

> 已過時：`CONFIG_READMARK`、分批開放 (`readmark_percent`)、`CONFIG_READMARK_TEST`、退回 brc
> (`export-brc3`) 都已拿掉，見上面「readmark: 已讀記錄一定由 readmark.svc 保存」。

`mbbsd/brc.c` 的舊已讀記錄 (brc v3) 仍是預設。在 `pttbbs.conf` 設
`#define CONFIG_READMARK 1` 會改用 BoF 的 read marks (`bof/readmarks.c`)，由
readmark.svc 保存：每個看板記「這個時間以前都讀過」加上已讀的區間，離開看板時依
`.DIR` 把中間沒有文章的區間接起來，照順序讀只佔一筆；同一人多個連線各自存檔時會逐板
合併，不再互相蓋掉。read marks 不讀 `.brc3` (`home/<c>/<id>/.brc3`、`brcstore/`)，
要先轉換，否則大家的已讀記錄會從頭開始 (一年內的文章變未讀)。

```bash
make -C bof/service/readmark install    # readmark.svc 和 readmark.ctl
bin/readmark.svc                    # 之後 shmctl init 會啟動它
bin/readmark.ctl import-brc3 -all
# pttbbs.conf 加上 #define CONFIG_READMARK 1，重新編譯並啟動
```

可以分批開放：只有 `usernum % 100` 小於 SHM 變數 `readmark_percent` 的連線用 read marks，
其他照舊用 brc (上站時決定，這次連線不再變)。SHM 新建時是 `READMARK_PERCENT` (預設 100)；
已經在跑的 SHM 原本是 0，也就是全部還用 brc：

```bash
bin/shmctl setglobal readmark_percent 5     # 先開 5%
bin/readmark.ctl metrics                    # 看負載，再慢慢調高到 100
```

還不想讓人用之前，可以先只測負載：`pttbbs.conf` 加 `#define CONFIG_READMARK_TEST 1`，
用 brc 的連線上站、進板時也會照樣問 readmark.svc (答案丟掉)，離站時把進過的看板的 brc
記錄合併進去，readmark.svc 承受差不多的負載，資料也一直是新的。

> - 還在 brc 的人照舊用 `USE_BRC_STORE`、`BRC_MAXSIZE`、`BRC_MAXNUM`、`BRCSTORE_DIR`；
>   `brcstore/` 不是預設位置時用 `import-brc3 -brcstore <dir>`。
> - 上站時 readmark.svc 會把比上次合併還新的 `.brc3` (brcstore 優先) 合併進來，所以調高比例
>   不用重跑 `import-brc3`；調低比例的人回到 brc 後，這段期間的已讀不在 `.brc3`。
> - readmark.svc 的資料在 `$BBSHOME/db/readmark.db/`，每人最多 256KB (最久沒讀的看板先丟)。
>   之前用舊版 `import-brc3` 匯入過的 (layout 1)，新版 readmark.svc 會拒絕啟動：
>   先 `mv db/readmark.db db/readmark.db.old` 再重新匯入。
> - 要退回 brc：先 `shmctl setglobal readmark_percent 0`（或拿掉 `CONFIG_READMARK`），等
>   用 read marks 的連線離站後，再 `readmark.ctl export-brc3 -percent <原本的比例>` 把這段期間的
>   已讀寫回 `.brc3`（`-dry-run` 先試；也可以 `-all` 或指定帳號）。brc 每板只記 80 篇，更舊的會
>   算已讀；沒有 read marks 的帳號，原本的 `.brc3` 不動。
> - 有 `brcstore/` 的帳號只轉 brcstore 的記錄，沒有的才讀家目錄的 `.brc3` (跟 brc.c 一樣)。
> - 轉換完確認沒問題後，`.brc3` 和 `brcstore/` 可以刪除。

---
## 2026-11-30: [feat(mailbox): Keep mails in UTF-8, by account](https://github.com/ptt/pttbbs/commit/500a1d54b384bc47cf96f221d1a81d0653ef76a1)

**mailbox: mailbox.svc 改存 UTF-8、信箱綁定帳號 (資料庫 layout 3)**

mailbox.svc 的資料庫改存 UTF-8 (跟 nest.svc 一樣，以後才能直接給 Lemmy)，已讀、標記等
也改成獨立欄位，並記下每個信箱的計數。家目錄裡的 `.DIR` 和 `M.*` 照舊是 Big5；開了
`CONFIG_MAILBOX` 時，mailer.svc 收到的站外信直接以 UTF-8 存進去，不再先轉成 Big5 而掉字
(emoji 之類在 mbbsd 看到的檔案裡是 `?`，資料庫裡還在)。

信箱的 key 改成「userid + 帳號的 firstlogin」，mailbox.svc 每次都到 `.PASSWDS` 查：
刪掉帳號後有人重新註冊同一個 ID，就算當時 drop 信箱失敗也看不到前一個人的信
(`mailbox.ctl verify -fix` 會清掉這種信箱)。信的內容改用流水號當 key，匯入時依序寫入，
`import-all` 也不再每個信箱都 fsync，只在最後 sync 一次。

已經用舊版 `mailbox.ctl import-all` 匯入過的站，新的 mailbox.svc 會拒絕舊格式 (layout 1、2)，
要重新匯入 (家目錄的信都在，只有垃圾桶會不見)：

```bash
pkill -TERM -x mailbox.svc
mv db/mailbox.db db/mailbox.db.old
make -C bof/service/mailbox install
bin/mailbox.svc
bin/mailbox.ctl import-all -j 8
bin/mailbox.ctl verify
```

> - mailer.svc 要一起更新 (`make -C bof/service/mailer install` 後重開)。
> - 家目錄還在、帳號已經不在的信箱不會匯入，結尾的 `without an account` 是它們的數量。
> - 帳號的 firstlogin 被改掉的話，那個帳號會看不到原本的信；要改時先 `mailbox.ctl drop` 再重新 `import`。
> - 確認沒問題後可以刪掉 `db/mailbox.db.old`。

---
## 2026-11-30: [refactor: Keep only scratch files in tmp/](https://github.com/ptt/pttbbs/commit/9e5b9741771d6f529338c179b75720465e6be1c5)

**tmp: 只放暫存檔；刪除的帳號、看板改放 purged/**

`tmp/` 以前混著各 process 的暫存檔、快取和要留著的東西（被刪帳號的 home、
被刪看板的 tgz、ussong），rotatelog 每週把整個 `tmp/` 打包。現在：

- `tmp/` 只放暫存檔，每個 process 一個 `tmp/<pid>/`，結束時刪掉；當掉留下的由
  `shmctl init` 清（不是 pid 的東西只列出來不刪）。crontab 的 `rm -f ~/tmp/*`
  拿掉。
- 要留著的改放 `purged/`：`home/<id>`（站長從這裡救回帳號）、
  `boards/<board>.tgz`、`songs/ussong.YYYYMMDD`、`trackmail/`。rotatelog 改成每週
  打包 `purged`。
- `banip.cache` 改放 `cache/`。

```bash
# 停站後，把 tmp/ 裡要留的搬到 purged/（被刪帳號的 home 是以 ID 命名的目錄）
mkdir -p ~/purged/home ~/purged/boards ~/purged/songs
mv ~/tmp/board_*.tgz ~/purged/boards/ 2>/dev/null
mv ~/tmp/ussong ~/purged/songs/ 2>/dev/null
mv ~/tmp/trackmail ~/purged/ 2>/dev/null
# 其餘的 ID 目錄搬到 ~/purged/home/，剩下的暫存檔可以刪
# etc/rotatelog.conf 的 "tmp weekly:sat snapshot" 改成 "purged weekly:sat snapshot"
# crontab 拿掉 "/bin/rm -f ~/tmp/*"
```

`tmp/` 現在可以掛成 tmpfs（選用，fstab 的寫法見 [docs/INSTALL.md](docs/INSTALL.md)）。
**一定要先把要留的東西搬到 `purged/` 再 mount**：mount 之後原本 `~/tmp` 的內容會被
蓋住看不到，被刪的帳號就救不回來。

```bash
# 停站、搬完上面的東西之後，以 root
echo 'tmpfs /home/bbs/tmp tmpfs rw,nosuid,nodev,noexec,noatime,size=2g,nr_inodes=1m,mode=0755,uid=bbs,gid=bbs 0 0' >> /etc/fstab
mount /home/bbs/tmp && findmnt /home/bbs/tmp
```

---
## 2026-11-30: [feat(mbbsd): Change mailboxes through BoF](https://github.com/ptt/pttbbs/commit/31fa50584700f2bb68348af54eaa9b4309d098e2)

**mailbox: 信箱改由 mailbox.svc 保管 (CONFIG_MAILBOX)**

開了 `CONFIG_MAILBOX` 之後，信箱由新的 `mailbox.svc` 存在 `$BBSHOME/db/mailbox.db/`，
`home/<c>/<id>/.DIR` 和 `M.*` 變成它的 cache，只有 mailbox.svc 會寫。mbbsd 和
`util/` 的工具改經 BoF (`bof_*_private_message()`) 寄信、標記、刪信；mailer.svc
收到的站外信也交給 mailbox.svc。
刪掉的信會進 mailbox.svc 的垃圾桶，信箱的資源回收筒 (`~`) 看的就是它，可以放回。
寄件備份和原信共用同一份內容，cache 裡是 hard link。

```bash
make -C bof/service/mailbox install   # mailbox.svc 和 mailbox.ctl
# pttbbs.conf 加上 #define CONFIG_MAILBOX 1，重新編譯並安裝（shmctl init 才會啟動 mailbox.svc）
# 停站，啟動 mailbox.svc 後（匯入期間的注意事項見 bof/service/mailbox/RUNBOOK.md）：
bin/mailbox.svc
bin/mailbox.ctl import-all -j 8    # 從 home/ 匯入，已匯入的會跳過
bin/mailbox.ctl verify
# 開站
```

> - 垃圾桶要定期清：cron 加上 `bin/mailbox.ctl purge -days 30`。
> - 沒開 `CONFIG_MAILBOX` 時跟以前一樣只用檔案，刪掉的信照舊進時光膠囊，不必跑 mailbox.svc。
> - 要退回只要拿掉 `CONFIG_MAILBOX` 重新編譯；這段期間的信都在 cache 裡，只有垃圾桶裡的信不會回來。
> - 刪帳號時信箱跟著家目錄搬到 `tmp/<id>`，mailbox.svc 裡的那份會刪掉；救回帳號時再從檔案匯入。
> - 維護速查見 `bof/service/mailbox/RUNBOOK.md`。

---
## 2026-11-30: [feat(gem): Move the board digest to the gem area](https://github.com/ptt/pttbbs/commit/c0ce95bf9670452a37374102d0de20a1984c0a7c)

**digest: 看板文摘改放在精華區**

> （註：此升級工具（`upgrade/digest_to_gem`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

看板文摘不再是看板裡另一份清單 (`boards/B/BOARD/.Names` 和 `G.*` 複本)，
而是看板精華區裡名為 `DIGEST` 的目錄「◆ [文摘]」：板主按 `g` 把文章複製進去
(不再設 FILE_DIGEST)，`Tab` 直接進入這個目錄。

用 `upgrade/digest_to_gem` 把舊的文摘搬進精華區，先以 dry-run 確認：

```bash
make -C upgrade digest_to_gem
./upgrade/digest_to_gem -v        # dry run
./upgrade/digest_to_gem -w        # 寫入；加 -r 會同時刪掉 .Names 和 G.*
```

> - 寫進 gem.svc (要先啟動)。
> - 條目用原文章的檔名 (`M.*`)，重跑或之後再按 `g` 都不會重複；想讓舊文摘排在前面，請在換新 mbbsd 前執行。
> - 以前收入文摘的文章不再受 FILE_DIGEST 保護，可以照常刪除。
> - 用 `#` 搜尋 AID 時，看板上找不到的文章 (包括舊文摘複本 `G.*` 的 AID) 若在看板文摘裡，會直接進入看板文摘並打開那篇。

---
## 2026-11-30: [refactor(mailer): Rename mail.svc to mailer.svc](https://github.com/ptt/pttbbs/commit/17737f528eedc8fa042d8bafa8105346247a8842)

**mailer: mail.svc 改名為 mailer.svc**

收寄站外信、打包私人資料的 `mail.svc` 改名為 `mailer.svc`（`bof/service/mailer`），
名字跟它做的事一致，也跟之後保管信箱的服務分開。socket、設定檔、spool、log 都跟著改名，
不會自動搬，請停掉舊的再手動搬：

```bash
pkill -TERM -x mail.svc
cd ~bbs
mv etc/mail.svc.conf etc/mailer.svc.conf    # 有的話
mv out/mail.svc out/mailer.svc              # 還沒寄出的信
mv log/mail.svc.log log/mailer.svc.log      # 要留的話
rm -f bin/mail.svc run/mail.svc.in.sock run/mail.svc.out.sock
make -C bof/service/mailer install
bin/mailer.svc                              # 或 bin/shmctl init
```

> - `util/bbsmail` 和 mbbsd 要一起重新編譯安裝，它們改連 `run/mailer.svc.in.sock`、`run/mailer.svc.out.sock`。
> - `rotatelog.conf` 裡的 `log/mail.svc.log` 改成 `log/mailer.svc.log`。

---
## 2026-11-29: [feat(mbbsd): List the lotteries in progress](https://github.com/ptt/pttbbs/commit/4cf130fcc3ba006d8b024482b1799338bf1c5193)

**lottery: 進行中的樂透清單 (X > T > L)，`util/openticket` 改為 `util/lottery`**

看板的 header 多了樂透標記 (`boardheader_t.lottery`，原本停用的連署文章篇數下限)，
清單只看 SHM 裡有標記的看板。舉辦樂透時 mbbsd 設標記，開獎完清掉。
開獎程式 `bin/openticket` 改為 `bin/lottery -o`，同一支也能檢查、修正標記。

```bash
make -C util install    # bin/lottery
bin/lottery -c          # 列出標記不符、開獎中斷、缺少項目的樂透
bin/lottery -f          # 修正 (一定要跑一次)
bin/lottery -p 365 -n   # 列出超過 365 天沒動、沒人下注的樂透 (已截止，或看板沒有板主)
bin/lottery -p 365      # 刪掉它們
bin/lottery -p 365 -a   # 連有板主的看板上、沒人下注的投注中樂透也刪
```

> - 這個 byte 以前可能存了舊的連署設定，不跑 `-f` 的話清單會多查一些看板，
>   而更新前就開始的樂透不會列出來。
> - 舊的 mbbsd 還會執行 `bin/openticket` 開獎 (不會清標記，之後 `-f` 可修正)；
>   所有連線都換成新的 mbbsd 後就可以刪掉它。
> - `-f` 也會修好卡住的看板：開獎中斷留下的 `ticket.end.lock` (超過一小時且沒有
>   開獎在跑) 改回 `ticket.end`，可以重新開獎；舊版設定樂透中斷留下、沒有有效
>   `ticket.items` 又沒人下注的 `ticket.end` 改名為 `ticket.end.bad`。有人下注的不動。

---
## 2026-11-14: [fix(bbs): Derive the anonymous ID from a site key, board and post day](https://github.com/ptt/pttbbs/commit/7a09d9b14bcc5eb0c61d3da62a622515c96d7db4)

**anonid: 匿名管理編號的站台 key**

> [!NOTE]
> 已移除：person 那一節起不再顯示匿名管理編號。

文章資訊 (`Q`) 的「匿名管理編號」改用站台 key `etc/anonid.key` 計算：
同一人同一天在同一個看板發的文，每個人看到的編號都一樣；沒有 key
就無法跨板、跨日比對，也查不出作者。

> - key 會在第一次有人對匿名文章按 `Q` 時自動建立 (權限 0600)，不需手動產生。
> - 請把它跟站台資料一起備份；換掉或遺失 key，所有匿名編號都會改變。
> - 換 key 之後，舊的 mbbsd 結束前仍用舊 key，新舊 session 看到的編號會不同。
> - 讀不到 key 時 `Q` 會顯示「無法取得」，原因記在 `log/anonid.log`。

---
## 2026-11-15: [feat(upgrade): Convert the old mute records in modlog.audit](https://github.com/ptt/pttbbs/commit/695816f905fdb5ac2b779c8c7d10723ef183715a)

**modlog: 舊禁言紀錄改為 modlog 格式**

> （註：此升級工具（`upgrade/convert_modlog_audit_mutes.py`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

從舊看板禁言歷史 (`muted.history`) 搬進 `modlog.audit` 的紀錄，改寫成 modlog 的格式，
讓整份稽核紀錄格式一致。禁言名單的 (L) 會從 `modlog.audit` 挑出禁言紀錄，重新產生
`boards/B/BOARD/muted.history` 來顯示 (`modlog.audit` 較新時才重做)，沒有轉換的舊紀錄也會照原樣列出。

建議停掉所有 mbbsd 後執行，先以 dry-run 模擬確認：

```bash
./upgrade/convert_modlog_audit_mutes.py --dry-run --verbose
./upgrade/convert_modlog_audit_mutes.py --keep
```

> - 執行者的帳號會保留在 `執行:`；但舊紀錄沒寫執行時的角色 (板主、小組長、站長…) 與來源 IP，所以角色一律顯示為「管理人員」，`執行:` 後面沒有 IP。時間只留到分。
> - `--keep` 會把原檔留成 `modlog.audit.orig`；可重複執行，已轉換的不會再動。

---
## 2026-11-10: [feat(upgrade): Move board muted.history to modlog.audit](https://github.com/ptt/pttbbs/commit/53ad724cb6503f4fda3967d6b063712b70efd096)

**modlog: 看板管理紀錄**

> （註：此升級工具（`upgrade/migrate_muted_history_to_modlog.py`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

板主、小組長、站長在看板上的管理動作與看板設定變更，改記入看板目錄下的
`modlog` (公開，板主可編輯) 與 `modlog.audit` (稽核紀錄，不可編輯)。
禁言 (水桶) 的設定也改記在這裡，所以舊的看板禁言歷史
`boards/B/BOARD/muted.history` 要搬成 `modlog.audit`。

請停掉所有舊 mbbsd後執行，建議先以 dry-run 模擬確認：

```bash
./upgrade/migrate_muted_history_to_modlog.py --dry-run
./upgrade/migrate_muted_history_to_modlog.py
```

> - 內容不變，直接改名；若 `modlog.audit` 已存在，舊紀錄會放在它前面。
> - 公開的 `modlog` 不會有舊紀錄，板主若需要可以自己把內容搬過去。

---
## 2026-11-06: [feat(mail): Integrate `mail.svc` into mbbsd](https://github.com/ptt/pttbbs/commit/0e6cb8ab65bd6087c659f95a1a22564182a7a59b)

**mail.svc: Mail service for bbsmail, outmail and Zip UserHome**

> 後來改名為 `mailer.svc`，見上面的 "mailer"；以下照當時的名稱。

新增 `service/mail`（`mail.svc`），把站外信的收、寄與「打包私人資料」集中處理：

> - 更新前先讓 `outmail` 把 `out/.DIR` 裡的信寄完（`bin/outmail -o`），再停掉它；
>   之後不需要再啟動 `outmail`。
> - `shmctl init` 會啟動 `bin/mail.svc`；不重跑 `shmctl init` 的話請手動執行。
> - 不再需要 `mutt`。relay 預設是 `RELAY_SERVER_IP`，可用 `mail.svc -smtp host:port` 指定。
> - 設定檔是 `etc/mail.svc.conf`（範例在 `sample/etc/mail.svc.conf`），
>   `key = value` 對應 `mail.svc` 的命令列參數，可用 `-conf` 指定別的檔案。
> - 寄出的信是 UTF-8 的 multipart/alternative（純文字 + HTML）。不能收這種信的收件者
>   （例如其他 BBS 站的 `xxx.bbs@ptt.cc`，或解析信件內容的 bot）可以在
>   `mail.svc.conf` 用 `plain = pattern` 列出，可重複多行或用逗號分隔：
>   `user@host`（單一地址）、`@host`（該網域）、`.host`（其子網域）、
>   `user@`（任何網域的 user）或 `.suffix@`（任何網域、帳號以 .suffix 結尾，如 `.bbs@`）。
>   這些收件者會收到跟舊 `outmail` 一樣的信：單一 text/plain，內文是原始檔案內容
>   （保留 ANSI 色碼，BBS 編碼，8bit）。`plain` 改了會自動重讀，其他設定要重啟。
>   ```bash
>   cp sample/etc/mail.svc.conf ~bbs/etc/
>   echo 'plain = .bbs@, bot@ptt.cc' >> ~bbs/etc/mail.svc.conf
>   ```

```bash
make -C service/mail install
make -C util install          # 新的 bbsmail
bin/mail.svc                  # 或 bin/shmctl init
bin/mail.svc -h               # 其他選項（-zip-limit、-max-age ...）
```

---
## 2026-10-30: [fix(vote): Count bvote from the votes' control files](https://github.com/ptt/pttbbs/commit/8913a6b2433bde1a86f907e66bd0b17d2d8d4d5b)

**poll: Count npolls from the polls' control files**

另見 [refactor(poll): Rename the board vote to poll](https://github.com/ptt/pttbbs/commit/490bf5f2fd7ea0d2042736454cfcfbcb4c5e5ce8)

> （註：此升級工具（`util/checkpolls`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

看板的投票數 `npolls`（`boardheader_t`）改為依各投票的 control 檔（`controlN`）
重新計算，不再在舉辦、結算、取消投票時加減。舊程式會讓 npolls 跟實際的投票脫節，
例如板主開投票時在輸入選項的地方斷線；npolls 降到 0 的看板，上面的投票既不會
列出也不會結算。新程式在板主進投票選單、使用者查看投票（npolls 為 0 時）以及
每日開票時修正 npolls，這些卡住的投票會被重新算進來：已過截止時間的會在下一次
每日開票時開票，並把結果貼到看板與 Record 板，即使那是很多年前的投票。

> [!IMPORTANT]
> **更新 mbbsd 之前，先用 `util/checkpolls` 檢查並封存卡住的投票。**
> 不需要關站：npolls 為 0 的看板，舊的 mbbsd 不會讀它的投票，開新投票也只會用
> 沒有 control 檔的編號。

```bash
# 編譯
make -C util checkpolls

# 1. 列出需要注意的看板與投票（只讀，不改任何檔案）
util/checkpolls

# 2. 預演：列出會被封存的投票（不搬任何檔案）
util/checkpolls -a ~/poll-archive

# 3. 確認清單後實際封存
util/checkpolls -a ~/poll-archive -y
```

最後再更新並重啟 mbbsd。

會被封存的是 npolls 為 0 的看板上，截止時間已超過一週的投票（含沒有選項的空投票）；
control 檔讀不到截止時間的，看它的修改時間。封存方式是把該投票的所有檔案
（`controlN`、`ballotsN`、`flagsN`、`descN`、`vtitleN`、`commentsN`、`vlogsN`、
`logconfN`、`limitedN`、`limitsN`、`vlockN`）搬到 `封存目錄/看板名稱/`，檔名不變，
不刪除，也不改 `.BRD`。一週內才截止的投票會保留，新程式修正 npolls 後照常開票。

- 封存目錄必須跟 BBSHOME 在同一個檔案系統上（例如放在 `~` 底下）。
- 搬每個投票之前，會再讀一次 `.BRD` 和 SHM 裡的 npolls，已經不是 0 就跳過。
- 封存目錄裡已有同名檔案的投票不會搬。搬到一半失敗時，已搬的檔案會搬回去；
  若搬不回去，會標示 `PARTLY archived` 並列出檔案位置，需手動處理。
  有任何投票沒封存成功時，結束碼是 1。
- 列表裡標示 `lock file left` 的投票，新舊程式都不會開票，需手動刪除 `vlockN`。
- `-v` 會列出所有有投票或 npolls 不為 0 的看板。BBSHOME 可以當最後一個參數指定。

---
## 2026-10-26: [feat(board): Migrate BM to numeric user_t](https://github.com/ptt/pttbbs/commit/cc10b9cca7f7c65bbd8b2e00fc8b2a2a4ba8d1ab)

**board, cache: Migrate boardheader_t BM to numeric user_t index**

> （註：此升級工具（`upgrade/board_posttype_to_file`、`upgrade/migrate_board_moderators`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

為將看板板主（BM）改為數值索引追蹤，`boardheader_t` 擴充支援數值化的板主結構：
- `moderators[MAX_BMs]`: 每個板主以 `user_t`（8 bytes，內含 1-based 使用者編號
  `int unum` 與註冊時間驗證 `time4_t firstlogin`）記錄，最多支援 4 位板主。
- 看板限制欄位搬移：為挪出空間讓未來板主可以增加到五位，看板限制設定欄位搬移至
  前面已廢棄的保留空間。

> [!CAUTION]
> **升級前重要前置作業（必讀）**：
> 1. **必須先執行過 `upgrade/board_posttype_to_file` 升級**：
>    因為 `boardheader_t` 內原有的發文分類欄位（`posttype[33]` 與 `posttype_f`）
>    空間已被 `moderators` 覆用，若先前尚未將分類匯出成檔案，直接執行此升級會
>    導致看板發文分類永久消失！升級前請務必先確認已轉換好 posttype。
> 2. **升級必須停機（關站）執行**：
>    此轉檔會直接改寫 `.BRD` 檔案內容，為避免運作中的 `mbbsd` 或相關 daemon
>    覆寫資料造成錯亂，升級時**必須關閉所有 BBS 相關服務與舊的 mbbsd**。

升級方式為執行 `upgrade/migrate_board_moderators`,  建議先以 dry-run 模擬確認:
```
./upgrade/migrate_board_moderators --dry-run ~/.BRD
```
再 進行實際轉換（預設會自動備份成 .BRD.bak）:
```
./upgrade/migrate_board_moderators ~/.BRD
```
最後重設或重載 SHM 快取並重啟 BBS 服務:
```
shmctl reload
```

---
# cleanup(pttstruct): Remove USE_COOLDOWN and HOTBOARDCACHE

正式移除 pttstruct 裡兩個已不再需要的條件定義。
注意若你原有使用，需要關站、重設SHM (`bbsctl ipcrm; shmctl init`) 或重開機

---
## 2026-10-23: [refactor(fileheader_t): Extend recommend to rating](https://github.com/ptt/pttbbs/commit/b500faf76a46378beef152c59c66b43e5ec502e5)

**fileheader, board: Combine pad and recommend into int16_t rating**

另見 [feat(upgrade): Add dir_recommend_to_rating conversion tool](https://github.com/ptt/pttbbs/commit/bca34a369ed49b3a9453c3417f8cc32cc18cd511)

> （註：此升級工具（`upgrade/dir_recommend_to_rating`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

為擴充推噓評價數值範圍並清理無用欄位，`fileheader_t` 將原本的 `char pad`（1 byte）
與 `char recommend`（1 byte）整合成 16 位元的 `int16_t rating`（2 bytes，佔用 offset 32..33）。

因舊格式在 x86（Little-Endian）架構下將推文數儲存在 offset 33，若直接讀取會導致數值錯位（移位 8 bits），
因此升級時**必須關站（停止所有 mbbsd 與相關服務）**，並執行轉換程式掃描全站看板目錄進行轉換：

```bash
# 編譯轉換程式
make -C upgrade dir_recommend_to_rating

# 建議先以 dry-run 模擬確認
./upgrade/dir_recommend_to_rating --dry-run ~/.BRD

# 關站後進行實際轉換（可選擇加上 --backup 自動備份 .DIR.bak）
./upgrade/dir_recommend_to_rating --backup ~/.BRD
```

轉換程式會自動走訪 `~/.BRD` 內的所有看板目錄，將看板文章索引 `.DIR` 及文摘索引 `.Names`
內的所有紀錄安全轉換為 `int16_t rating`。程式內建特徵比對與防呆機制，
已轉換的看板會自動略過以避免重複轉換。完成全站轉檔後再重啟 BBS 服務。

---
## 2026-10-02: [refactor(board): Move posttype to per-board file](https://github.com/ptt/pttbbs/commit/3de6ba6c2537d72ce252e279a6be8c54aa7ae701)

**board, mbbsd: Move posttype to per-board files**

> （註：此升級工具（`upgrade/board_posttype_to_file`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

將原本固定存在 `boardheader_t` 內的 `posttype` 與 `posttype_f`
改為直接讀寫各看板目錄下的檔案 `boards/<B>/<board>/posttype`。

昇級時需匯出既有分類設定（可隨時在背景執行，不影響運行中的 BBS 服務）：
`./upgrade/board_posttype_to_file`

---
## 2026-10-02: [refactor(board): Split boardheader_t title](https://github.com/ptt/pttbbs/commit/0d74c0b74957b3937bd532202603c71622ddd869)

**board, cache: Split boardheader_t title**

> （註：此升級工具（`upgrade/board_split_title`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

把原本混合類別、符號與主題的 `boardheader_t.title` 拆分成：
- `bclass`: 4 bytes 看板類別名稱 + `\0` (5 bytes)
- `pad_symbol`: 2 bytes (原本的符號改由 `brdattr` 的 `BRD_GROUPBOARD` /
  `BRD_SYMBOLIC` 即時繪製，不再存於字串內)
- `desc`: 42 bytes（`BTLEN + 1`，`BTLEN` 由 48 調為 41，長度剛好為原本主題的 41
  bytes + `\0`）

看板二進位結構維持 256 bytes，且 `desc` 在 `.BRD` 檔案中的 offset 維持在 offset
7 不變。 昇級時請先關閉所有舊的 `mbbsd` 與相關 daemon，執行
`upgrade/board_split_title`, 再 `shmctl reload` 重載 cache 後重啟 BBS 服務。

## 2026-09-26: [shm, util, mbbsd: Replace sorted utmp with direct user session table](https://github.com/ptt/pttbbs/commit/082637f628574961b5eb7ad11a4290dfd91cf669)

**shm, util, mbbsd: Replace sorted utmp with direct user session table**

把原本 SHM->sorted 的 UTMP tables 改為以 UID 直接定址的反向查表（`utmp_user`）
，不需全表排序。這個 patch 需要關站停止所有舊的 `mbbsd`，砍掉執行中的
`utmpsortd`（`killall -9 shmctl`）並重設 UTMP 的 SHM（`shmctl reset` 或
`shmctl init`）。

## 2026-09-26: [read, bbs, search: Replace SR.* and refer with `search.svc`](https://github.com/ptt/pttbbs/commit/5b5ea525ce7deddc39c5890d02871b68639b9f3f)

**read, bbs, search: Replace SR.* and refer with `search.svc`**

停用搜尋快取的 .DIR，改用獨立的 `search.svc` 管理。
`*.svc` 在 `shmctl init` 時會被叫起來，但如果要不關站昇級，請記得
要另外執行它。

## 2026-09-26: [bbs, cache: Replace .DIR.bottom with boardheader_t](https://github.com/ptt/pttbbs/commit/27031078a21e3e332ad76214005b653dfc8c47f0)

**bbs, cache: Replace .DIR.bottom with boardheader_t**

把置底 `.DIR.bottom` 改成只追蹤 index, 用 AID 的方式記在 boardheader_t 內。
請關站轉換(或起碼停掉所有舊 mbbsd)。轉換程式 `upgrade/dir_bottom_to_bh` 已移除，
尚未轉換的站台請從 git 歷史 (27031078a) 取回使用。

## 2026-09-26: [service/friend, talk, bbs: Offload friend_online](https://github.com/ptt/pttbbs/commit/ac36e788da05ae873962bcd9cc521e298b6b629b)

**service/friend, talk, bbs: Offload friend_online**

把好友的計算移出 mbbsd 之外，有點像加強版的 UTMPD。
一樣因為是獨立的 `friend.svc`, 如果不重跑 `shmctl init` 請手動執行該 svc。

## [feat(make): Move to GNU Make](https://github.com/ptt/pttbbs/commit/9e33145939a2f9353c39b85ba7600d3115f9d7dc)

由 BSD Make (bmake, pmake) 改用 GNU Make。 可以設定
`export MAKEFLAGS="-j$(nproc)"` 來加速編譯。

## [cleanup(trans): Remove the trans/ folder](https://github.com/ptt/pttbbs/commit/ba24e2db30314589adedaad4d2cb9b3a90b751cf)

不再維護其它 BBS 資料的轉換程式。

## [refactor(fileheader_t): Change filemode to 16 bits](https://github.com/ptt/pttbbs/commit/ad89efbcce3e00dda83ccc9097865b84cfd90bf0)

這是個可能會造成檔案不相容的修改。
理論上在 Little-endian 架構的機器上沒有問題不用另外轉換，
Big-endian (現代應該幾乎沒有了?) 請自行想辦法。

## [cleanup(recycle): Always enable the time capsule](https://github.com/ptt/pttbbs/commit/2938463053279e682d973a978167967dbc704817)

Time Capsule based 資源回收筒改為預設且唯一的刪除系統。
deleted 跟 junk 只剩保存刪除的精華區目錄所用，暫時還沒有替代方案。

## [feat(2FA): Support two-factor authentication](https://github.com/ptt/pttbbs/commit/12ceb7b6b3e402080204fcada3ad1f41107a33ca)

`userec_t` 的 `_unused4[0]` 被移作 2FA 的狀態，昇級前建議先
確保一下站內帳號的 `_unused4[0]` 都是空的 (0)。

## [`cleanup(mbbsd)`: Remove `m_loginmsg` feature](https://github.com/ptt/pttbbs/commit/184c4bef594b61e2205dc80df1fbd5d427843f4d)

移除了進站水球，請改用編輯進站畫面代替。

## [feat(acl): Make USE_NEW_BAN_SYSTEM official](https://github.com/ptt/pttbbs/commit/2797906a27078de060a24dbb81e6d6a898e09bb2)

配合 Y2038 修正， `USE_NEW_BAN_SYSTEM` 相關條件被移除，未來一律只支援
新式的看板水桶系統。 如果您的系統尚未轉換，請參考
[r5149_waterban.sh](https://github.com/ptt/pttbbs/commit/7099257c55c69b979d4a782c90877100a82ab82e)

## 2026-07-31: [`cleanup(reg)`: make `FOREIGN_REG` always enabled](https://github.com/ptt/pttbbs/commit/c5fb4285f5b6d6994a8e52c6eef5ba88e49133ed)

`FOREIGN_REG` 變成標準行為，且 `FOREIGN_REG_DAY` 相關行為被移除。

## 2026-07-31: [`cleanup(talk)`: remove obsolete `NOKILLWATERBALL` feature](https://github.com/ptt/pttbbs/commit/71f93737f971cb005d5f96f6ad87d417677cbef5)

`NOKILLWATERBALL` 已被移除，如果之前有使用，注意 SHM 大小會有變化要重新 init。正常站台應該沒使用，可正常升級。

> [!WARNING]
> 注意在此 patch 後有不少移除各種不需要的選項的相關修改，多半是不影響系統行為 (`INNTIMEZONE`) 或是只有非常老的系統才有差 (`RFORK`)，或是早已被視為必要的選項 (如 `CONVERT`, `DBCSAWARE`, `BMCHS`, `ALLOW_FREE_TN_ANNOUNCE`, `FOREIGN_REG`)。
> 若系統的新行為不符合您的需求請自行修改。

## 2026-07-28: [`feat(passwd, #112)`: Support long passwords up to 72 chars](https://github.com/ptt/pttbbs/commit/d3d68907893ca321069358edaf01afcf75d69e5f)

密碼系統自此版本開始升級增加 bcrypt, 支援 72 字元內的密碼。

為了避免衝擊使用者已有習慣（主要是利用超過 8 個字元會被忽略來輸入亂數尾碼的人），目前的設定是「如果你設定的是 8 個字元以前的短密碼，一切照舊，輸入超過 8 個字元會被忽略；但如果你設定了 9 個字元以上的長密碼，則未來輸入時完全不會被忽略。」

程式上沒有要設定或升級的地方，但請確實的通知使用者。

另，此 patch 未包含完整使用者界面修正。請一併套用下個 patch:
- [`refactor(ui, #112): Consolidate new password input and confirmation logic`](https://github.com/ptt/pttbbs/commit/2db36a605114d24d745c7a50b7af9c9685506c8a)

## 2026-07-28: [`feat(xchatd)`: Use firstlogin token for xchatd auth](https://github.com/ptt/pttbbs/commit/44493f6131d564d0751821bc4b61a2b4e82e3e2c)

聊天室通訊協定更新，升到此版後請記得要重開 `xchatd` 與所有的 `mbbsd`, 不然會無法進入聊天室。

## 2026-07-27: [`[upgrade]` `cleanup(upgrade)`: Remove outdated upgrade tools](https://github.com/ptt/pttbbs/commit/797ec89a843421d27045a4604449104f2bf33da0)

許多舊的 upgrade script 已移除，如果從非常舊的版本升級，請自行找到還能編譯的中間版本來跑 upgrade。

## 2019-03-14: `[shm]`

`OUTTA_TIMER` 已經被移除。現代作業系統 (至少 Linux 和 FreeBSD) 在各硬體平台上都有支援 vDSO 之類的機制，可以讓 `gettimeofday` 不用 syscall 進 kernel 就取得目前的時間。此機制就如同原先 `OUTTA_TIMER` 的設計，但免卻了我們自己跑 daemon 做同步。

## r5939: `[shm]`

為了減少升級 BBS 時資料結構不相容的情形，SHM 裡的 `now` 現在變為一直都有（即使沒開 `OUTTA_TIMER` 選項）。如果您的 BBS 沒開 `OUTTA_TIMER` 請記得打開後重編 + 重跑，或是手動把 `now` 移掉。

## r5885: `[expire]`

`util/expire` 格式修改，不再看 `days`/`minp`。
為避免誤砍，設定檔也同時改名為 `expire2.conf`。請自行調整。

## r5858: `[birthday]`

> （註：此升級工具（`upgrade/r5858_birth`）已移除。請先 `git checkout a9cb22a63`（[a9cb22a63](https://github.com/ptt/pttbbs/commit/a9cb22a63447fab99c78f309b959210dd334674c)）跑完這一步的升級，再更新到新版。）

不再要求輸入生日，直接要求輸入是否已滿十八歲，減少儲存的使用者個資。
請跑一下 `upgrade/r5858_birth` 用已知生日重建是否滿十八歲的資料。

## r5748: `[typecheck]`

Makefile 現在會多執行 `mbbsd/testsz`，並在其中確保 `userec_t` 等結構大小正確（主要是確認 `time4_t` 與其它自行定義的變數沒有導致 data size 不合）。

## r5734: `[cleanup]`

`userec_t` 裡很多東西以後可能要挪作它用，跑一下 `upgrade/r5734` 可以把資料清空。早作早好。

## r5662: `[banip]`

banip 的 record size 由 `unsigned long` 改為 `in_addr_t`。
在 64-bit 環境上使用的人請全部 (`common`, `util`, `mbbsd`) `make clean` 再 `make all`。
`~bbs/tmp/banip.cache` 也要記得砍掉重建。

## r5653: `[banip]`

`util/banip.pl` 跟 `include/banip.h` 改由 `etc/banip.conf` 取代，以後加 banip 不用再重新編譯程式，只要修改 `banip.conf` 並重啟 bbs (`bbsctl restart`) 即可。
另可將 `etc/banip.conf` 加入 `etc/editable` 方便編輯。

## r5640: `[build]`

Makefile 調整，現在會自動偵測系統內有無 `ccache` 與 `clang`；有的話就自動啟用（`clang` 的優先權高於 `gcc`）。建議使用 `clang 3.0` 以上的版本。
若不想使用 `clang` 請加上參數: `make WITHOUT_CLANG=1`

## r5540: `[configs]`

注意不少 `include/config.h` 的選項改名了，同時也提供了較完善的開關設定方法。
大部份的 LOG 現已集中到 `LOG_CONF_*`。

## r5453: `[ziphome]`

`ZipHome` 增加了 exclude list (範例在 `sample/etc/ziphome.exclude`)。

## r4992: `[ccw chat]`

此版後更新了交談(talk)與聊天室(chat)的核心，另外稅率也在之前的版本有改動。
交談 (talk) 的 protocol 自此版後有所不同，所以升級時要重開。

## r4938: `[remove blog]`

自此版後我們將移除部落格 (blog) 的相關程式碼。
若有此需要的站請自行維護。

## r4886: `[dbcs]`

加了 repeat detection 的 DBCS 還不錯，所以正式脫離使用 detection 界面的日子。
有需要作全站轉換的人請自見拿 `r4871` 去改。

> [!NOTE]
> 或許未來可以把 `DBCSAWARE` 的 conditional compile flag 拿掉

## r4871: `[uflag]`

由於兩個 uflag 實在太容易令人寫錯、而且 uflag 的空間還很大，決定把 `uflag`/`uflag2` 整合。
請注意 `util/bbsmail` 要重 build (因為它會看 `(cuser.uflags2 & REJ_OUTTAMAIL)`)。

## r4848: `[water mode]`

決定把 `uflag2` 的 `WATERMODE` (2 bit) 移出來放到獨立的變數。
`uflag` / `uflag2` 還是放單一 bit 的東西較好。

## r4841: `[shm size tag]`

由於站台設定變動後導致 SHM 大小不同 (eg, `MAX_BOARDS`) 然後有 utility 沒 build 到的問題再次發生，所以我們開啟了 size check。請重 build 所有程式並重開 SHM。

## r4826: `[numlogindays, lastseen]`

`numlogins` 的算法有調整，並且改名為 `numlogindays`；
`lastlogin` 也多了一個叫 `lastseen` (別人 `talk->query` 到的值)。
`lastlogin` 只要登入就一定會更新，`lastseen` 則否。

另，這個 `r4826` 的 upgrade 是 optional 的，不跑也 ok，只是看你要不要一併調整 `numlogin` 的值。

## r4483: `[mbbsd command option]`

從這版開始, `mbbsd` 的 command line 參數改變，使用 `getopt` 處理參數。

原本：
```bash
$ mbbsd 23 3000
```
改成：
```bash
$ mbbsd -d -p 23 -p 3000
```

`mbbsd`, `bbsrf`, `bbsctl` 得一起更新, 並記得 install。
若自己有另外寫 start-up script, 記得修改。

## r4306: `[SHM/from_alias]`

故鄉從此版起有所調整。
原 `from_alias` 改成 `from_ip` 方便直接照 IP 排序。（SHM 大小理應沒有變動）
`currutmp->from` 改為純顯示用。

為正確排序也避免舊 `talk.c` 把 `from_ip` 拿去查 `from_alias` 的表，在安裝此 patch 後請記得重編 `shmctl` 跟 `mbbsd` 並關站後重新執行 `shmctl`。

## r4194: `[PASSWD/STRUCT]`

*** PASSWD 調整：此板把 `r3968` 的空間拿來放職業與電話了，請關站並執行 `upgrade/r4194_passwd` 升級。

> [!IMPORTANT]
> 由此版起，我們把禁止 padding 的宣告加進會寫入 disk 的結構裡。
> 要注意事項是如果你之前已經因為各種原因造成 padding 了，請自行寫轉換程式或是註解掉 `pttstruct.h` 內的 `PACKSTRUCT`。
> 各結構的參考大小都已標上。`mbbsd/testsz.c` 現在可以方便你計算與比較各結構大小。

## r4151: `[REGISTER]`

由於 PTT1/PTT2 轉換測試一切正常，正式改用 Regform v2 的程式碼。
請比照 `r4035` 確定你已經把 `register.new` 給轉移好了。

## r4132: `[REGISTER]`

`upgrade/r4132_reglog2db.py` 可以幫助你把 `register.log` 轉換成 sqlite3 資料庫。
未來可利用這個資料庫進行認證資料的重建。（`r4194` 有較簡易的重建工具）

## r4051: `[CONF]`

所有的 `GLOBAL_*` 板名定義現全改為 `BN_*`。
請記得更新你的 `pttbbs.conf`。

## r4035: `[REGISTER]`

註冊系統導入 Regform v2, 請用 `upgrade/r4035_regnew` 轉移已填註冊單。
(`Regform2` 可由 `USE_REGFORM2` 開啟)

## r3968: `[CHICKEN]`

把 Chicken 搬出 `PASSWD`, 並且改用 `mmap` 同步。
請記得關站後執行 `upgrade/r3968_chicken` 轉移資料後再重開 BBS。

## r3153: `[CHESS]`

chess framework update.

> [!WARNING]
> Chess protocols are NOT backward compatible.
> RESTART WHOLE system to ensure correctness.

## r2459: `[SHM]`

`SHM_t` 增加版本號碼，若版本不合請關站重開。

## r2374: `[SHM]`

把 `ptt.linux` merge 到 trunk。
`SHM_t` 中所有的 pointer 都改成 index 了。
由於這個更動有改到 SHM 的結構，所以請在關站之後再將新版本上線。

## r2366:

trunk 與 stable 第一次分枝。

## r2341: `[SHM]`

`SHM_t` update，為了修某一個 race condition 並拿掉幾個沒在用的欄位。
由於這個更動有改到 SHM 的結構，所以請在關站之後再將新版本上線。

## r2273: `[PASSWDS]`

對於 `userec_t` structure 的一些修改, 以下這些動作得在 bbs 關掉之後進行：
1. 請到 `util/` 下 `make passwdconverter`
2. 執行 `passwdconverter` 會把 `BBSHOME/.PASSWDS` 轉換之後產生 `BBSHOME/.PASSWDS.trans.tmp`
3. 用這個檔蓋掉 `.PASSWDS` 就好了 :)

## r2176: `[SHM]`

`etc/domain_name_query` 改為 `etc/domain_name_query.cidr`。
格式為 CIDR format，您可以直接拿 Ptt/Ptt2 目前所使用的設定檔來用。
由於這個更動有改到 SHM 的結構，所以請在關站之後再將新版本上線。

## r1409: `[etc]`

`expire` 程式修正，原本的用法是 `expire [days [maxp [minp]]]`。
現在透過 `getopt()` 來做，變成 `expire [-d days] [-M maxp] [-m minp] [board names]`。
最後面可以指定傳統一群板名，若不指定的話表示 "全部看板"。
請檢查你的 crontab!

## [from OpenPTT 1.0.2]

`.DIR` 有變，`.BOARDS` 變 `.BRD`, ...
請見 PTT2 PttSrc 板
