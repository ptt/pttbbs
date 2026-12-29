# mailer.svc 維護速查

以下都以 bbs 身分在 `$BBSHOME` 下執行。mailer.svc 收寄站外信、打包私人資料；
信箱本身（`CONFIG_MAILBOX`）是 mailbox.svc，見
[../mailbox/RUNBOOK.md](../mailbox/RUNBOOK.md)。

| 檔案 | 內容 |
|---|---|
| `run/mailer.svc.in.sock` | `util/bbsmail`（MTA 執行）把站外信交進來 |
| `run/mailer.svc.out.sock` | mbbsd 寄站外信、打包私人資料 |
| `out/mailer.svc/` | 外寄信的 spool |
| `etc/mailer.svc.conf` | 設定（範例 `sample/etc/mailer.svc.conf`），`key = value` 對應 `mailer.svc -h` |
| `etc/mailog` | 站外信收信紀錄 |
| `log/mailer.svc.log` | log |

## 啟動、重開、停止

- 啟動：`bin/mailer.svc`（`bin/svc.ctl start-all` / `bin/shmctl init` 也會啟動）。
- 重開：`bin/mailer.ctl restart`；停止：`bin/mailer.ctl stop`；
  `bin/mailer.ctl ping` 看兩個 socket 是否都有回應。
- 改了 `mailer.svc.conf`（`plain` 以外）要重開。`plain` 改了會自動重讀。
- 停掉的期間：
  - 站外信：`bbsmail` 回 `EX_TEMPFAIL`，MTA 之後會重送，不會掉信。
  - 外寄信：已進 spool 的重開後繼續寄；寄不出去超過 `max-age`（預設 24h）
    就放棄。
  - 信箱不受影響（在 mailbox.svc），站內寄信、刪信照常。

## 收不到站外信

- `grep <id> etc/mailog | tail`、`tail log/mailer.svc.log`。
- 帳號不存在或設定拒收站外信會被退回（`REJECT`）。其他錯誤（包括開了
  `CONFIG_MAILBOX` 時 mailbox.svc 沒開、信箱被鎖住）回暫時錯誤，MTA 會重送。
- 大於 32 MB 的信不收。

## 寄不出去

- `ls out/mailer.svc/` 看 spool，`grep -i relay log/mailer.svc.log`。
- relay 是 `smtp`（預設 `RELAY_SERVER_IP`），用 `mailer.svc.conf` 或
  `mailer.svc -smtp host:port` 指定。
- 對方看不懂 HTML 信（舊 BBS、bot）：在 `mailer.svc.conf` 加 `plain = ...`。

## 手動寄信、收信

內容從檔案或 stdin 讀，主旨和內容用終端機的編碼（`-encoding`）。

- 寄站外信（測 relay、寄通知）：
  `bin/mailer.ctl send -subject 測試 someone@example.com < note.txt`。
  寄件者預設 `SYSOP`（`-from` 可給 BBS 帳號或本站位址如
  `bot@MYHOSTNAME`）；內容當 BBS 文章轉 HTML，`-text` 只寄純文字。
- 模擬 MTA 交進一封站外信：`bin/mailer.ctl deliver <id> < mail.eml`
  （完整 RFC 822，含 header）。
- 打包私人資料：`bin/mailer.ctl ziphome <id> someone@example.com`。

## 打包私人資料

- 大於 `zip-limit`（預設 25 MB）的不寄，使用者會收到站內信說明。
- 一次打包幾個家目錄是 `zip-workers`（預設 1）。

## 常見狀況

- `another instance is running`：已經有 mailer.svc，或上次沒關乾淨（用
  `bin/mailer.ctl restart`）。
  `pgrep -fa mailer.svc` 看還在不在；不在就再啟動一次（它會清掉舊的 socket）。
