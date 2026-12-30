[English](/README.md) | [简体中文](/README.zh_CN.md) | [繁體中文](/README.zh_TW.md) | [日本語](/README.ja.md) | [Русский](/README.ru.md) | [فارسی](/README.fa.md) | [Tiếng Việt](/README.vi.md) | [Español](/README.es.md) | [Türkçe](/README.tr.md) | [Українська](/README.uk.md) | [Português (Brasil)](/README.pt_BR.md)

<p align="center">
  <img src="./media/m-ui_logo.png" alt="m-ui logo" width="420">
</p>

# m-ui

[![Release](https://img.shields.io/github/v/release/RomanovCaesar/m-ui.svg)](https://github.com/RomanovCaesar/m-ui/releases)
[![Build](https://img.shields.io/github/actions/workflow/status/RomanovCaesar/m-ui/release.yml.svg)](https://github.com/RomanovCaesar/m-ui/actions)
[![Go Version](https://img.shields.io/github/go-mod/go-version/RomanovCaesar/m-ui.svg)](https://github.com/RomanovCaesar/m-ui/blob/main/go.mod)
[![Downloads](https://img.shields.io/github/downloads/RomanovCaesar/m-ui/total.svg)](https://github.com/RomanovCaesar/m-ui/releases/latest)
[![License](https://img.shields.io/github/license/RomanovCaesar/m-ui.svg)](https://github.com/RomanovCaesar/m-ui/blob/main/LICENSE)

一個以 [Mihomo](https://github.com/MetaCubeX/mihomo) 為核心的伺服器管理面板。操作流程參考 3x-ui，介面提供 shadcn（預設）、Material Design 3 和 Apple 液態玻璃（Liquid Glass）三種主題，設定模型使用 Mihomo 原生 YAML。面板支援 11 種語言。

> [!IMPORTANT]
> 本專案只應用於您擁有或獲授權管理的伺服器和網路。請遵守所在地法律、上游服務商條款，以及您所存取服務的使用政策。

完整文件請參閱 [m-ui Wiki](https://github.com/RomanovCaesar/m-ui/wiki/Home.zh_CN)（簡體中文）。也歡迎關注我們的 [Telegram 頻道](https://t.me/MihomoUI) 取得開發動態。

<p align="center">
  <img src="./media/screenshots/inbounds.png" alt="入站與用戶端" width="900">
</p>

## 功能

**面板與 Mihomo**
* 儀表板顯示系統、流量、連線和 Mihomo 狀態；面板啟動時自動啟動 Mihomo
* 產生並驗證 Mihomo 原生 YAML，可預覽和下載原始設定
* 從 MetaCubeX 官方 Release 切換 Mihomo 版本，更新 GeoIP / GeoSite / MetaDB
* 完整備份與還原：設定、Inbound、Multi-control 身分（可選還原）、跨面板快取、訂閱範本和 Multi-control 用戶端裝置
* **從 3x-ui 一鍵遷移：** 匯入 `x-ui.db`（v2.9.3–v3.10.2）或 Xray 的 `config.json`，入站、帶限額/到期/流量的用戶端、出站、負載平衡和路由規則都會加到面板現有內容旁邊；Mihomo 做不到的部分寫進可下載的轉換日誌
* 儲存的變更直接套用到執行中的 Mihomo，不用重新啟動：其他用戶端不會斷線，會斷線的變更會先詢問；核心意外結束後自動重新啟動
* 兩步驟驗證登入，支援驗證器 App 和復原碼
* Telegram 通知：用戶端、登入、憑證和核心事件，每日彙總，以及可選的加密自動備份
* API Token：供指令碼和機器人使用，分唯讀、管理用戶端和完整權限三種
* 流量歷史：整台伺服器、每個入站和每個用戶端，可看 24 小時到 90 天
* 介面支援英文、簡體中文、繁體中文、日文、俄文、波斯文、越南文、西班牙文、土耳其文、烏克蘭文和巴西葡萄牙文

**Inbound 與 Client**
* 支援 `mixed`、`socks`、`http`、`shadowsocks`、`snell`、`vmess`、`vless`、`trojan`、`hysteria2`、`tuic`、`anytls`、`mieru`、`sudoku`、`shadowquic`、`trusttunnel`、`naive`、`tunnel` 和 `hysteria2-realm` 監聽
* TLS、Reality、ShadowTLS、RestTLS、TLSMirror、JLS、Trojan SS、XHTTP、mKCP、Mekya 和混淆設定
* 每個 Client 的憑證、流量配額、到期時間、流量重設週期、到期自動續期和線上狀態；Inbound 也可設定總量和到期
* 可限制每個 Client 同時上線的 IP 數
* 分享連結、QR Code、透過 Mihomo listener YAML 匯入 Inbound、批次重設流量
* 用戶端總覽：所有入站的用戶端在一張表裡，可搜尋、篩選和批次操作（延期、加流量、重設、啟用、停用、複製、刪除）

**訂閱**
* 瀏覽器訂閱頁，顯示用量、配額、到期時間和節點，可一鍵匯入 Clash Caesar
* **訂閱範本**：每個訂閱都是完整的用戶端設定，可使用內建的中國 / 俄羅斯 / 伊朗範本，也可匯入自己的 Mihomo 範本，並可從下載連結更新
* 為 Mihomo/Clash、Stash、sing-box、Surge、Surfboard、Loon、Quantumult X、Egern 產生完整設定；為 V2Box、V2RayNG、Shadowrocket 等分享連結類用戶端提供節點清單
* 節點位址和連接埠：訂閱裡的節點可以使用公網 IP、中轉或 NAT 連接埠，面板則只在 Tailscale 等內網開放
* 每個使用者獨立的訂閱 token，可選獨立訂閱連接埠

**Mihomo 設定**
* Basics：執行模式、直連 IP 版本、IPv6、TCP 並行、統計、日誌、基礎分流、DNS 和網域嗅探
* Outbounds（包括 Snell、WireGuard、OpenVPN）和策略組，支援表單、原生 YAML 和分享連結轉換
* 訂閱來源：伺服器出站可以使用訂閱連結裡的節點；`select` 策略組可以在面板裡切換節點
* 由上而下比對的路由規則，支援 `AND` 組合規則
* 規則集：依他人維護的網域和 IP 清單分流，內建常用清單，自動更新
* Cloudflare WARP 出站，以及依國家和電信業者選擇的 VPNGate 家用寬頻出口

**Multi-control**
* 沒有主節點的 P2P 面板網路，使用簽章身分
* 在受信任的面板之間加密同步 Inbound
* 跨面板訂閱聚合
* 面板總覽：查看所有已配對面板的版本、負載、網速、今日流量和在線用戶端數
* 用戶端裝置：[Clash Caesar](https://github.com/RomanovCaesar/clash-caesar) 匯入外掛檔案、用面板管理員帳號登入一次，即可查看網路裡所有面板的在線情況，並透過任一個能連上的面板拉取各面板訂閱或融合訂閱

## 截圖

<table>
  <tr><td width="50%"><img src="./media/screenshots/dashboard.png" alt="儀表板"><br><sub>儀表板</sub></td><td width="50%"><img src="./media/screenshots/client-edit.png" alt="用戶端：配額、到期、流量重置與自動續期"><br><sub>用戶端：配額、到期、流量重置與自動續期</sub></td></tr>
  <tr><td width="50%"><img src="./media/screenshots/outbounds.png" alt="出站與策略組"><br><sub>出站與策略組</sub></td><td width="50%"><img src="./media/screenshots/routing.png" alt="分流規則"><br><sub>分流規則</sub></td></tr>
  <tr><td colspan="2" align="center"><img src="./media/screenshots/panel-overview.png" alt="面板總覽" width="75%"><br><sub>面板總覽</sub></td></tr>
  <tr><td width="50%"><img src="./media/screenshots/xray-import.png" alt="從 Xray / 3x-ui 匯入"><br><sub>從 Xray / 3x-ui 匯入</sub></td><td width="50%"><img src="./media/screenshots/theme-shadcn-dark.png" alt="shadcn 主題（深色）"><br><sub>shadcn 主題（深色）</sub></td></tr>
  <tr><td width="50%"><img src="./media/screenshots/theme-md3.png" alt="Material Design 3 主題"><br><sub>Material Design 3 主題</sub></td><td width="50%"><img src="./media/screenshots/theme-liquid.png" alt="液態玻璃主題"><br><sub>液態玻璃主題</sub></td></tr>
</table>

## Linux 安裝

在使用 systemd 或 OpenRC 的 Linux 上以 `root` 執行：

```bash
bash <(curl -Ls https://raw.githubusercontent.com/RomanovCaesar/m-ui/main/install.sh)
```

安裝程式會詢問面板連接埠（直接按 Enter 則隨機選一個未被占用的），並產生 16 位面板路徑、14 位使用者名稱和 16 位密碼，安裝結束時只顯示一次存取網址和憑證。也可以明確指定：

```bash
bash <(curl -Ls https://raw.githubusercontent.com/RomanovCaesar/m-ui/main/install.sh) \
  --port 34567 \
  --path MyPanelA1b2C3d4 \
  --username AdminUserA1234 \
  --password 'ChangeThisA12345'
```

m-ui 安裝在 `/usr/local/m-ui`，資料儲存在 `/usr/local/m-ui/data`。安裝程式也會下載適用於目前架構的 Mihomo 核心；已有核心預設保留，加上 `--update-mihomo` 才會替換。

`m-ui update` 會升級 m-ui 並保留全部設定。更新前會把資料目錄快照到 `data/backups/`，保留最近 3 份。

Release 提供 `386`、`amd64`、`arm64`、`armv5`、`armv6`、`armv7` 和 `s390x` 的 `m-ui-linux-<architecture>.tar.gz`，以及 `m-ui-windows-amd64.zip`。

## Docker

Docker 映像檔適用於 Linux amd64，內含 m-ui 和一個固定版本、經過校驗的 Mihomo 核心。Compose 使用 host 網路，面板裡新增的 Inbound 連接埠不需要額外的連接埠對應即可使用。

```bash
git clone https://github.com/RomanovCaesar/m-ui.git
cd m-ui
cp .env.example .env
docker compose up -d --build
docker compose logs m-ui
```

如果 `MUI_PASSWORD` 和 `MUI_PATH` 為空，首次啟動會自動產生，並在日誌裡顯示一次存取網址和憑證。每個版本也會發布 `ghcr.io/romanovcaesar/m-ui:<tag>` 和 `latest`；映像檔可用時，可以用 `docker compose pull` 取代本機建置。資料儲存在 `m-ui-data` 和 `m-ui-core` 兩個磁碟區；除非確定要刪除，否則不要執行 `docker compose down -v`。

## TLS 憑證

首次互動安裝時可以選擇：Let's Encrypt 網域憑證、Let's Encrypt 短期 IPv4 憑證、既有憑證和私鑰，或略過 TLS。安裝後執行：

```bash
m-ui ssl
```

選單可以申請網域和 IP 憑證；80 連接埠無法使用時，可透過 Cloudflare DNS API 申請網域與萬用字元憑證；也可以續期、撤銷、檢視憑證，以及套用既有憑證。憑證檔案只有葉憑證時，m-ui 會自動補齊憑證鏈，因為 Mihomo Party、FlClash 等用戶端會拒絕這種憑證。

## 管理指令

```text
m-ui                  interactive menu
m-ui start | stop | restart | status | logs
m-ui settings | configure | set-port
m-ui reset-credentials | reset-path
m-ui update | update-menu | ssl
m-ui enable | disable | clear-logs | uninstall
m-ui --lang <code>    menu language, e.g. m-ui --lang zh-tw
```

管理選單支援和面板相同的 11 種語言，並會記住你的選擇。安裝程式維持英文。

## 文件

以下 Wiki 頁面為簡體中文：

* [安裝](https://github.com/RomanovCaesar/m-ui/wiki/Installation.zh_CN)、[面板設定](https://github.com/RomanovCaesar/m-ui/wiki/Configuration.zh_CN)
* [從 3x-ui 遷移](https://github.com/RomanovCaesar/m-ui/wiki/Migrating-from-3x-ui.zh_CN)
* [Inbounds 與 Clients](https://github.com/RomanovCaesar/m-ui/wiki/Inbounds.zh_CN)、[Mihomo 設定](https://github.com/RomanovCaesar/m-ui/wiki/Mihomo-Settings.zh_CN)
* [訂閱](https://github.com/RomanovCaesar/m-ui/wiki/Subscriptions.zh_CN)、[訂閱範本](https://github.com/RomanovCaesar/m-ui/wiki/Subscription-Templates.zh_CN)
* [Multi-control](https://github.com/RomanovCaesar/m-ui/wiki/Multi-control.zh_CN)、[Cloudflare WARP](https://github.com/RomanovCaesar/m-ui/wiki/Cloudflare-WARP.zh_CN)、[VPNGate](https://github.com/RomanovCaesar/m-ui/wiki/VPNGate.zh_CN)
* [維護與管理](https://github.com/RomanovCaesar/m-ui/wiki/Maintenance.zh_CN)、[API](https://github.com/RomanovCaesar/m-ui/wiki/API.zh_CN)、[常見問題](https://github.com/RomanovCaesar/m-ui/wiki/Common-questions-and-problems.zh_CN)

## 開發

在 Windows 上從原始碼執行，面板網址為 `http://127.0.0.1:2053`，帳號 `admin` / `admin`：

```powershell
.\scripts\run.ps1
```

建置 Windows 和 Linux amd64 執行檔，或全部 Release 壓縮檔：

```powershell
.\scripts\build.ps1
.\scripts\build-release.ps1
```

使用 `go test ./...` 和 `go vet ./...` 驗證。版本號取自 `MUI_VERSION` 或目前的 Git tag，透過 `-X main.version=...` 注入。原始碼結構和發布流程見[開發與發布](https://github.com/RomanovCaesar/m-ui/wiki/Development.zh_CN)，介面實作見 [`LIQUID-GLASS.md`](LIQUID-GLASS.md)。

## 致謝

* [MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo)：代理核心與設定模型
* [MHSanaei/3x-ui](https://github.com/MHSanaei/3x-ui)：介面資訊密度與操作流程
* [Sub-Store](https://github.com/sub-store-org/Sub-Store)：用戶端訂閱格式的參考實作
* [liquid-glass-webgl](https://github.com/martin65536/liquid-glass-webgl)：液態玻璃控制項（Apache-2.0，見 [`NOTICE`](NOTICE)）
* [Lucide](https://lucide.dev) 與 [Material Symbols](https://github.com/google/material-design-icons) 圖示、[Geist](https://github.com/vercel/geist-font) 與 [Roboto](https://github.com/googlefonts/roboto-classic) 字型：shadcn 和 Material Design 3 主題（ISC、Apache-2.0、OFL-1.1，見 [`NOTICE`](NOTICE)）

## 授權

m-ui 採用 [GNU General Public License version 3](LICENSE) 授權。Mihomo 分享連結轉換程式碼的 GPL-3.0 來源說明見 [`internal/mihomoconvert/NOTICE.md`](internal/mihomoconvert/NOTICE.md)。
