# PTT BBS (pttbbs)

批踢踢實業坊 (PTT BBS) 核心系統原始碼。

## 快速入門與文件

- **快速安裝**：請參考 [`docs/INSTALL.md`](docs/INSTALL.md) 以及 [`docs/guide/FAQ.md`](docs/guide/FAQ.md)
- **維護速查**：[`docs/RUNBOOK.md`](docs/RUNBOOK.md)（nest.svc、gem.svc 的備份與取回）
- **詳細文件**：請見 [`docs/`](docs/) 目錄或查閱 [PttBBS Wiki](https://github.com/ptt/pttbbs/wiki)
- **問題回報與討論**：
  - 批踢踢實業坊：`telnet://ptt.cc` 的 `PttCurrent` 看板
  - 線上瀏覽看板：[PttCurrent 看板](https://www.ptt.cc/bbs/PttCurrent/index.html) 與 [精華區](https://www.ptt.cc/man/PttCurrent/index.html)

---

## 目錄結構說明

### 根目錄與說明文件

- **`LICENSE`**：本軟體各檔案在未另外指定時的授權方式（GPL v2）。請注意部份檔案使用不同的授權（如 BSD License）。由於 GPL 的限制，授權不相容的程式碼已預設為不使用，並提供 GPL 相容版本的替代用程式碼以維持功能完整，詳情與設定請參見各檔案內文。
- **[`UPDATING.md`](UPDATING.md)**：重大更新與版本升級說明紀錄
- **`docs/`**：各項文件說明目錄
  - [`INSTALL.md`](docs/INSTALL.md)：快速安裝指引
  - [`RUNBOOK.md`](docs/RUNBOOK.md)：維護速查，指向各服務的 RUNBOOK
  - [`HISTORY.md`](docs/HISTORY.md)：沿承歷史與發展腳步
  - [`DONATE.md`](docs/DONATE.md)：贊助方式說明
  - [`guide/`](docs/guide/)：操作與設定的手冊
    - [`tools.md`](docs/guide/tools.md)：管理工具（bbsctl、shmctl、mbbsd 的 Makefile 參數）
    - [`FAQ.md`](docs/guide/FAQ.md)：常見問題（如 shared memory、group 設定等）
    - [`nest_migration.md`](docs/guide/nest_migration.md)：切換到 nest.svc
    - [`register.md`](docs/guide/register.md)：帳號註冊與認證設定
  - [`tech/`](docs/tech/)：技術資訊與規格（AID、BRC、我的最愛、pfterm 與連線程式相容性、pmore 動畫、聊天訊息、功能鍵；[`proto/`](docs/tech/proto/) 從 `mbbsd/` 原始碼產生函式說明的工具）
  - [`outdated/`](docs/outdated/)：已過時、僅供參考的舊文件（2002 年架站隨筆、OpenPtt）

---

### 設定與範例檔 (`sample/`)

- `crontab`：提供 BBS 執行時需透過 crontab 定時排程執行的範例設定
- `pttbbs.sh`：FreeBSD rc 自動啟動服務範例 (`/usr/local/etc/rc.d`)
- `rc.local`：Linux rc 自動啟動服務範例 (`/etc/rc.local`)
- `pttbbs.conf`：完整範例設定檔
- `pttbbs_minimal.conf`：最小化範例設定檔

---

### 核心程式與目錄

- **`include/`**：標頭檔 (Header files)
- **`common/`**：跨模組共用程式庫 (Common library)
- **`mbbsd/`**：BBS 文字模式 (Terminal / Telnet) 主程式
- **`daemon/`**：背景服務與輔助伺服程式
  - `angelbeats/`：小天使相關服務
  - `banipd/`：IP 封鎖動態判斷服務 (experimental)
  - `barebone/`：Daemon 伺服程式骨架
  - `boardd/`：看板文章服務 (for Web)
  - `commentd/`：推文記錄服務 (experimental)
  - `fromd/`：故鄉 (IP/Domain) 查詢服務
  - `logind/`：海量登入前導與連線分流服務
  - `mand/`：精華區文章服務 (for Web)
  - `regmaild/`：註冊 Email 驗證與寄送服務
  - `wsproxy/`：WebSocket 至 Telnet BBS 代理轉接服務 (experimental)
