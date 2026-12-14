# PTT BBS 聊天訊息 (Chat Message, chatmsg) 架構

本文件說明線上使用者之間的即時訊息：聊天訊息（傳統稱「水球」，程式與協定裡叫 chatmsg）、
聊天 (Talk) 與聊天室。主要程式在 `mbbsd/chat.c` / `include/chat.h`，交付走 ipc.svc。

---

## 1. 概念

比照 Messenger，訊息只有一種：

| 型別 | UI | 說明 |
| :--- | :--- | :--- |
| `CHAT_MSG` | 聊天訊息視窗 | 1 對 1 的聊天訊息（水球），可以在任何畫面收到 |
| `CHATROOM_MSG` | 聊天室 | 多人、分頻道的聊天 (xchatd) |

- **聊天 (Talk)**：在使用者名單選人按 Enter / `t`（選單預設 `(T)聊天`），`chat_ui_talk()`
  直接打開聊天訊息視窗並停在對方那個連線的分頁。
  沒有呼叫、接受，也不佔用對方畫面；訊息就是一般的聊天訊息。
- 呼叫與接受（`make_connection_to_somebody()` / `talkreply()`）只剩棋類遊戲使用。
  舊版 mbbsd 送來的 talk 呼叫若被接受，會回拒絕理由並在這邊打開聊天訊息視窗。

---

## 2. 交付 (ipc.svc)

```
 [ 發送端 mbbsd ]                                   [ 接收端 mbbsd ]
  chatmsg_write() / 訊息視窗輸入
  chat_msg_deliver() -> chatmsg_send_full()
     --( IPC_TYPE_CHATMSG_SEND )--> ipc.svc --( IPC_TYPE_CHATMSG_DELIVER, 指定 pid )-->
                                                     chat_on_msg_deliver()
     <--( 立即 ACK: 0 / -2 不在線上 / -3 太多 / -5 失敗 )--
```

- ipc.svc 放進目標連線的佇列就回 ACK，不等對方處理；pid 為 0 時送給該帳號所有連線。
- 沒有人寫別人的 utmp。`userinfo_t.msgcount` 只由接收端自己更新（名單上的「收到 N 則訊息」）；
  `deprecated_msgs[]` 只是為了 SHM 版面保留的空間。
- ipc.svc 不記錄訊息內容。

---

## 3. 發送與拒收

`chatmsg_write()`（單行輸入）和聊天訊息視窗共用同一套檢查：

1. 自己的呼叫器 (`chatmsg_check_own_pager`)：關閉時詢問是否打開。
2. 內容檢查：`content_precheck()` / `content_check(CONTENT_KIND_CHATMSG)`，並去掉控制碼。
3. 對象驗證 (`chatmsg_validate_recipient`)，小天使由 resolver（`angel.c`）處理。
4. 拒收 (`chatmsg_is_rejected`)：在對方拒絕名單上、對方 `CHATMSG_OFF`，或對方
   `CHATMSG_FRIENDONLY` 而我們不是好友時拒收（`CHATMSG_ACCEPTS`）；
   `CHATMSG_SEND_ALOHA`（上站通知）與站長不受限。
5. 寫入自己的 `writelog`（`fn_writelog`），交付後記錄到儲存區。

---

## 4. 接收與儲存

`chat_on_msg_deliver()`：

1. `record_incoming_msg()` 把訊息附加到 `tmp/<pid>/chat__all` 與該對象的
   `tmp/<pid>/chat_<userid>_<pid>`（每筆是 `chat_rec_t`），並寫入 `writelog`。
2. 在聊天訊息視窗或 livepost 裡（non-modal）只送出 `VKEY_EV_CHATMSG` 事件；
   否則在底部顯示一行提示，可彈出時 (`can_pop_msg_ui`) 等使用者按任意鍵。
   編輯、聊天室、呼叫中等模式只響鈴並顯示，不等待。

儲存區只存在這次連線的 scratch 目錄，登出即消失；長期紀錄是 `writelog`。

---

## 5. 聊天訊息視窗

`Ctrl-R`（`chat_global_key_hook`，`VKEY_HOOK_PRIO_CHATMSG`）打開 `chat_ui_message()`。在視窗裡
（包括從聊天進來）使用者的 mode 是 `CHATMSG`（原本的 `TALK`），名單顯示「聊天訊息 userid」
（目前分頁的對象；[全部] 或小天使分頁不顯示對象），離開時還原原本的 mode。
標題是「聊天訊息  自己 → 對象」；小天使回小主人時是「小天使 → 小主人 XXX」（resolver 的 `title`）。

| 按鍵 | 功能 |
| :--- | :--- |
| `Tab` / `Shift-Tab` (`^F` / `^G`) | 切換分頁：[全部] 與各對象（未讀標 `*`） |
| `Ctrl-R` | [全部] 裡往前選訊息並指定回覆對象；其他分頁切到最新來訊 |
| `PgUp` / `PgDn` | 捲動回顧 |
| `/clear` (`/c`, `/cls`) | 只清掉畫面，儲存區不動；之後 `PgUp` 會再看到全部 |
| `Ctrl-S` | 把目前分頁上次 `Ctrl-S` 之後的對話（含 `/clear` 掉的）寄到自己信箱 |
| `Ctrl-Z` / `F1` | 說明 |
| `UF_CHAT_OFO` 時 `^R`/`↓`、`^T`/`↑`、`Enter` | 先選對象（切換對象、開始輸入），`←` 離開 |
| 空行 / `Ctrl-C` | 離開 |

聊天室共用同一個視窗引擎（`chat_ui_run()`），也支援 `PgUp`/`PgDn`、`/clear` 與 `Ctrl-S`，
離開時詢問是否把紀錄存成備忘錄。

---

## 6. 紀錄 (`writelog`)

`chat_show_log()` 用 `more()` 顯示 `writelog`，之後可選擇寄回信箱 (M)、清除 (C) 或保留 (R)。

---

## 7. 小天使

小天使訊息用 `MSGMODE_FROMANGEL` / `MSGMODE_TOANGEL`，由 `angel.c` 註冊的
`chat_resolver_t` 決定發送者顯示、對象驗證、拒收規則與分頁名稱；
沒有註冊 resolver 時，回覆小天使的訊息一律失敗，不會以真實帳號送出。
