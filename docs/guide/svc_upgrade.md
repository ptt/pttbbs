# 升級服務的資料格式

nest.svc、gem.svc、mailbox.svc 換資料格式（layout）時共用的做法。各服務自己的細節
（轉換的指令、會看到的統計）在它的 RUNBOOK；這裡是流程。

## 怎麼選

照轉換要多久選（`_agents/rules/data_conversion.md`）：

| 要多久 | 做法 |
|---|---|
| 一兩個小時內，服務停著可以接受 | 停掉服務，`upgrade -to` 轉成新 db 再換上（各服務的 RUNBOOK） |
| 更久，轉換期間唯讀可以接受 | **lock + 轉成新 db**（下面） |
| 更久，連唯讀都不行 | 線上轉：新版服務同時讀新舊格式，背景慢慢轉 |

兩種都用 `upgrade -to`：舊 db 原封不動（也是退路），轉換照存放順序讀一遍、多核心轉、
依序寫，不刪東西，最快。lock 的好處是轉換期間還能讀，停服務只有換目錄的幾秒；gem.svc
實測一兩個小時就轉完，停掉轉比較簡單。

## lock + 轉成新 db

以 `<svc>` 代表服務（`gem`、`mailbox`、`nest`），`<new>.ctl` 是新版程式 build 出來
還沒 install 的 ctl。

### 先試（不影響線上）

```
<svc>.ctl backup try-upgrade
<new>.ctl upgrade -to /v/<svc>-try db/<svc>.db/backup/try-upgrade   # 量時間、看統計
```

用新版的 `extract-backup` 抽幾個出來看（它也開得了 data 目錄）。

### 正式升級

```
<new>.ctl lock -all upgrading               # 鎖成唯讀；舊版服務也懂
<svc>.ctl backup before-upgrade
<new>.ctl upgrade -to db/<svc>.db.new db/<svc>.db/backup/before-upgrade
<svc>.ctl stop                              # 從這裡起停幾秒
mv db/<svc>.db db/<svc>.db.old && mv db/<svc>.db.new db/<svc>.db
make -C <src>/bof/service/<svc> install && bin/<svc>.svc
bin/<svc>.ctl unlock -all                   # 鎖跟著寫進新 db 了
```

- 全部鎖住一律用 `-all`；不要打 `'*'`（shell 會展開成檔名，命令列已不收）。協定上
  全部是 `*`。
- `upgrade -to` 最後會 verify；有問題就別換，刪掉 `db/<svc>.db.new` 回報。
- 中斷了就刪掉 `db/<svc>.db.new` 重跑。
- 要放得下新舊兩份（轉 UTF-8 時內容大約多三成）。
- 確定沒問題再刪 `db/<svc>.db.old`；有問題就停掉新版、`mv` 回來、換回舊版程式再
  `unlock -all`。
- 鎖住之後才建立的看板或精華區沒有鎖，換上新 db 後也不會在（mailbox 的 `-all` 例外：
  它是一把總鎖，新信箱也鎖住）。

### 鎖住時使用者會看到什麼

讀都不受影響，只有寫入被擋：

| 服務 | 全部鎖住 | 被擋的 | mbbsd 的訊息 |
|---|---|---|---|
| gem.svc | `gem.ctl lock -all` | 收錄、整理、刪除、改標題；點歌不放上動態看板（信照寄） | 「精華區維護中，暫時無法修改」 |
| nest.svc | `nest.ctl lock-community -all` | 發文、推文、投票、修改、刪文 | 「看板維護中，暫時無法寫入」 |
| mailbox.svc | `mailbox.ctl lock -all` | 寄進來、刪、標記、放回；站外信由 MTA 之後重送 | 目前只是一般的失敗訊息（待補） |

## 現況

| 服務 | `upgrade -to` |
|---|---|
| gem.svc | 有：layout 3 → 4（UTF-8，欄位），見 [gem 的 RUNBOOK](../../bof/service/gem/RUNBOOK.md) |
| nest.svc | 目前沒有待升級的格式 |
| mailbox.svc | 目前沒有待升級的格式 |

之後要給 nest.svc 或 mailbox.svc 換格式時，照這個流程做 `upgrade -to`，那時再把
gem.svc 的「依序讀、平行轉、依序寫」抽成共用的 package。
