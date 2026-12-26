package app

// Messages of Naive and Sudoku v2 (naive.go, sudoku_v2.go).
func init() {
	registerServerMessages(map[string][10]string{
		"Sudoku v2 的服务端私钥必须是 32 字节密钥的 Base64URL 编码": {
			"The Sudoku v2 server private key must be a 32-byte key in Base64URL",
			"Sudoku v2 的伺服器端私鑰必須是 32 位元組金鑰的 Base64URL 編碼",
			"Sudoku v2 のサーバー秘密鍵は、32 バイトの鍵を Base64URL で表したものにしてください",
			"Закрытый ключ сервера Sudoku v2 должен быть 32-байтным ключом в Base64URL",
			"کلید خصوصی سرور Sudoku v2 باید کلیدی ۳۲ بایتی با کدگذاری Base64URL باشد",
			"Khóa riêng tư của máy chủ Sudoku v2 phải là khóa 32 byte mã hóa Base64URL",
			"La clave privada del servidor Sudoku v2 debe ser una clave de 32 bytes en Base64URL",
			"Sudoku v2 sunucu özel anahtarı, Base64URL ile kodlanmış 32 baytlık bir anahtar olmalıdır",
			"Закритий ключ сервера Sudoku v2 має бути 32-байтовим ключем у Base64URL",
			"A chave privada do servidor Sudoku v2 deve ser uma chave de 32 bytes em Base64URL",
		},
		"Sudoku v2 至少需要一个客户端": {
			"Sudoku v2 needs at least one client", "Sudoku v2 至少需要一個用戶端", "Sudoku v2 には少なくとも 1 つのクライアントが必要です",
			"Для Sudoku v2 нужен хотя бы один клиент", "Sudoku v2 دست‌کم به یک کلاینت نیاز دارد", "Sudoku v2 cần ít nhất một máy khách",
			"Sudoku v2 necesita al menos un cliente", "Sudoku v2 için en az bir istemci gerekir", "Для Sudoku v2 потрібен принаймні один клієнт", "O Sudoku v2 precisa de pelo menos um cliente",
		},
		"Sudoku v2 的 UDP Mode 为 force 时不监听 TCP，不能使用 HTTP Mask 或 Fallback": {
			"Sudoku v2 does not listen on TCP with UDP Mode force, so HTTP Mask and Fallback cannot be used",
			"Sudoku v2 的 UDP Mode 為 force 時不監聽 TCP，不能使用 HTTP Mask 或 Fallback",
			"Sudoku v2 は UDP Mode が force のとき TCP で待ち受けないため、HTTP Mask と Fallback は使えません",
			"При UDP Mode force Sudoku v2 не прослушивает TCP, поэтому HTTP Mask и Fallback недоступны",
			"در Sudoku v2 با UDP Mode برابر force روی TCP گوش داده نمی‌شود، پس HTTP Mask و Fallback قابل استفاده نیستند",
			"Khi UDP Mode là force, Sudoku v2 không lắng nghe TCP nên không thể dùng HTTP Mask hoặc Fallback",
			"Con UDP Mode force, Sudoku v2 no escucha en TCP, por lo que no se pueden usar HTTP Mask ni Fallback",
			"UDP Mode force iken Sudoku v2 TCP dinlemez, bu yüzden HTTP Mask ve Fallback kullanılamaz",
			"З UDP Mode force Sudoku v2 не прослуховує TCP, тому HTTP Mask і Fallback недоступні",
			"Com UDP Mode force, o Sudoku v2 não escuta em TCP, então HTTP Mask e Fallback não podem ser usados",
		},
		"Naive 监听 udp（QUIC）时必须配置证书和私钥": {
			"Naive needs a certificate and private key to listen on udp (QUIC)", "Naive 監聽 udp（QUIC）時必須設定憑證和私鑰",
			"Naive で udp（QUIC）を使うには証明書と秘密鍵が必要です", "Для прослушивания udp (QUIC) Naive нужны сертификат и закрытый ключ",
			"Naive برای گوش دادن روی udp (QUIC) به گواهی و کلید خصوصی نیاز دارد", "Naive cần chứng chỉ và khóa riêng tư để lắng nghe udp (QUIC)",
			"Naive necesita certificado y clave privada para escuchar en udp (QUIC)", "Naive’in udp (QUIC) dinlemesi için sertifika ve özel anahtar gerekir",
			"Для прослуховування udp (QUIC) Naive потрібні сертифікат і закритий ключ", "O Naive precisa de certificado e chave privada para escutar em udp (QUIC)",
		},
		"Naive 入口必须配置证书和私钥；只有监听 127.0.0.1 并由本机反向代理提供 TLS 时才能省略": {
			"A Naive inbound needs a certificate and private key; they may be left out only when it listens on 127.0.0.1 behind a local reverse proxy that provides TLS",
			"Naive 入站必須設定憑證和私鑰；只有監聽 127.0.0.1 並由本機反向代理提供 TLS 時才能省略",
			"Naive インバウンドには証明書と秘密鍵が必要です。省略できるのは、127.0.0.1 で待ち受け、同じマシンのリバースプロキシが TLS を提供する場合だけです",
			"Для входящего Naive нужны сертификат и закрытый ключ; их можно не указывать только при прослушивании 127.0.0.1 за локальным обратным прокси с TLS",
			"ورودی Naive به گواهی و کلید خصوصی نیاز دارد؛ فقط وقتی روی 127.0.0.1 و پشت پروکسی معکوس محلی دارای TLS گوش می‌دهد می‌توان آن‌ها را حذف کرد",
			"Inbound Naive cần chứng chỉ và khóa riêng tư; chỉ có thể bỏ trống khi lắng nghe 127.0.0.1 sau một reverse proxy cục bộ cung cấp TLS",
			"Una entrada Naive necesita certificado y clave privada; solo se pueden omitir si escucha en 127.0.0.1 detrás de un proxy inverso local que aporte TLS",
			"Naive girişi için sertifika ve özel anahtar gerekir; yalnızca 127.0.0.1 dinlenirken ve TLS’yi yerel bir ters vekil sağlarken boş bırakılabilir",
			"Для вхідного Naive потрібні сертифікат і закритий ключ; їх можна не вказувати лише під час прослуховування 127.0.0.1 за локальним зворотним проксі з TLS",
			"Uma entrada Naive precisa de certificado e chave privada; só podem ser omitidos quando ela escuta em 127.0.0.1 atrás de um proxy reverso local que forneça TLS",
		},
		"Naive 的拥塞控制仅在监听 udp（QUIC）时生效": {
			"Naive congestion control only applies when listening on udp (QUIC)", "Naive 的壅塞控制僅在監聽 udp（QUIC）時生效",
			"Naive の輻輳制御は udp（QUIC）で待ち受ける場合にのみ有効です", "Управление перегрузкой Naive действует только при прослушивании udp (QUIC)",
			"کنترل ازدحام Naive فقط هنگام گوش دادن روی udp (QUIC) اثر دارد", "Điều khiển tắc nghẽn của Naive chỉ có tác dụng khi lắng nghe udp (QUIC)",
			"El control de congestión de Naive solo se aplica al escuchar en udp (QUIC)", "Naive tıkanıklık denetimi yalnızca udp (QUIC) dinlenirken geçerlidir",
			"Керування перевантаженням Naive діє лише під час прослуховування udp (QUIC)", "O controle de congestionamento do Naive só vale ao escutar em udp (QUIC)",
		},
		"Naive 至少需要一个启用的客户端": {
			"Naive needs at least one enabled client", "Naive 至少需要一個啟用的用戶端", "Naive には有効なクライアントが少なくとも 1 つ必要です",
			"Для Naive нужен хотя бы один включённый клиент", "Naive دست‌کم به یک کلاینت فعال نیاز دارد", "Naive cần ít nhất một máy khách đang bật",
			"Naive necesita al menos un cliente activado", "Naive için en az bir etkin istemci gerekir", "Для Naive потрібен принаймні один увімкнений клієнт", "O Naive precisa de pelo menos um cliente ativado",
		},
		"Naive 不支持 Reality / ShadowTLS / RestTLS / JLS 等传输层伪装": {
			"Naive does not support Reality, ShadowTLS, RestTLS, JLS or similar transport camouflage", "Naive 不支援 Reality / ShadowTLS / RestTLS / JLS 等傳輸層偽裝",
			"Naive は Reality / ShadowTLS / RestTLS / JLS などの偽装に対応していません", "Naive не поддерживает Reality, ShadowTLS, RestTLS, JLS и подобную маскировку",
			"Naive از Reality، ShadowTLS، RestTLS، JLS و پوشش‌های مشابه پشتیبانی نمی‌کند", "Naive không hỗ trợ Reality, ShadowTLS, RestTLS, JLS và các kiểu ngụy trang tương tự",
			"Naive no admite Reality, ShadowTLS, RestTLS, JLS ni camuflajes similares", "Naive; Reality, ShadowTLS, RestTLS, JLS ve benzeri gizlemeyi desteklemez",
			"Naive не підтримує Reality, ShadowTLS, RestTLS, JLS та подібне маскування", "O Naive não aceita Reality, ShadowTLS, RestTLS, JLS nem disfarces semelhantes",
		},
		"Naive 没有 mux-option 选项": {
			"Naive has no mux-option", "Naive 沒有 mux-option 選項", "Naive に mux-option はありません", "У Naive нет параметра mux-option", "Naive گزینهٔ mux-option ندارد",
			"Naive không có tùy chọn mux-option", "Naive no tiene la opción mux-option", "Naive’de mux-option seçeneği yoktur", "Naive не має параметра mux-option", "O Naive não tem a opção mux-option",
		},
		"Naive 没有 allow-insecure 选项，客户端始终校验证书": {
			"Naive has no allow-insecure option: clients always verify the certificate", "Naive 沒有 allow-insecure 選項，用戶端一律驗證憑證",
			"Naive に allow-insecure はありません。クライアントは常に証明書を検証します", "У Naive нет параметра allow-insecure: клиенты всегда проверяют сертификат",
			"Naive گزینهٔ allow-insecure ندارد؛ کلاینت‌ها همیشه گواهی را بررسی می‌کنند", "Naive không có tùy chọn allow-insecure: máy khách luôn kiểm tra chứng chỉ",
			"Naive no tiene la opción allow-insecure: los clientes siempre verifican el certificado", "Naive’de allow-insecure seçeneği yoktur: istemciler sertifikayı her zaman doğrular",
			"Naive не має параметра allow-insecure: клієнти завжди перевіряють сертифікат", "O Naive não tem a opção allow-insecure: os clientes sempre verificam o certificado",
		},
		"Naive Protocol 只能是 https、quic 或 http": {
			"Naive Protocol must be https, quic or http", "Naive Protocol 只能是 https、quic 或 http", "Naive Protocol は https、quic、http のいずれかにしてください",
			"Naive Protocol должен быть https, quic или http", "Naive Protocol باید https، quic یا http باشد", "Naive Protocol phải là https, quic hoặc http",
			"Naive Protocol debe ser https, quic o http", "Naive Protocol https, quic veya http olmalıdır", "Naive Protocol має бути https, quic або http", "Naive Protocol deve ser https, quic ou http",
		},
	}, []serverMessagePattern{
		{`^Sudoku v2 客户端 (.+) 的 Key 必须是 32 字节私钥的 Base64URL 编码$`, "The Key of Sudoku v2 client $1 must be a 32-byte private key in Base64URL", [9]string{
			"Sudoku v2 用戶端 $1 的 Key 必須是 32 位元組私鑰的 Base64URL 編碼", "Sudoku v2 クライアント $1 の Key は、32 バイトの秘密鍵を Base64URL で表したものにしてください",
			"Key клиента Sudoku v2 $1 должен быть 32-байтным закрытым ключом в Base64URL", "Key کلاینت Sudoku v2 $1 باید کلید خصوصی ۳۲ بایتی با کدگذاری Base64URL باشد",
			"Key của máy khách Sudoku v2 $1 phải là khóa riêng tư 32 byte mã hóa Base64URL", "La Key del cliente Sudoku v2 $1 debe ser una clave privada de 32 bytes en Base64URL",
			"Sudoku v2 istemcisi $1 için Key, Base64URL ile kodlanmış 32 baytlık bir özel anahtar olmalıdır", "Key клієнта Sudoku v2 $1 має бути 32-байтовим закритим ключем у Base64URL",
			"A Key do cliente Sudoku v2 $1 deve ser uma chave privada de 32 bytes em Base64URL"}},
		{`^Sudoku v2 客户端 (.+) 的 Key 与 (.+) 相同$`, "Sudoku v2 clients $1 and $2 have the same Key", [9]string{
			"Sudoku v2 用戶端 $1 的 Key 與 $2 相同", "Sudoku v2 クライアント $1 と $2 の Key が同じです", "У клиентов Sudoku v2 $1 и $2 одинаковый Key", "Key کلاینت‌های Sudoku v2 $1 و $2 یکسان است",
			"Máy khách Sudoku v2 $1 và $2 có cùng Key", "Los clientes Sudoku v2 $1 y $2 tienen la misma Key", "Sudoku v2 istemcileri $1 ve $2 aynı Key değerine sahip", "Клієнти Sudoku v2 $1 і $2 мають однаковий Key",
			"Os clientes Sudoku v2 $1 e $2 têm a mesma Key"}},
		{`^Sudoku v2 的 Table Type 只能是 prefer_ascii 或 prefer_entropy: (.+)$`, "Sudoku v2 Table Type must be prefer_ascii or prefer_entropy: $1", [9]string{
			"Sudoku v2 的 Table Type 只能是 prefer_ascii 或 prefer_entropy: $1", "Sudoku v2 の Table Type は prefer_ascii か prefer_entropy にしてください: $1", "Table Type для Sudoku v2 должен быть prefer_ascii или prefer_entropy: $1",
			"Table Type در Sudoku v2 باید prefer_ascii یا prefer_entropy باشد: $1", "Table Type của Sudoku v2 phải là prefer_ascii hoặc prefer_entropy: $1", "Table Type de Sudoku v2 debe ser prefer_ascii o prefer_entropy: $1",
			"Sudoku v2 Table Type prefer_ascii veya prefer_entropy olmalıdır: $1", "Table Type для Sudoku v2 має бути prefer_ascii або prefer_entropy: $1", "Table Type do Sudoku v2 deve ser prefer_ascii ou prefer_entropy: $1"}},
		{`^Sudoku v2 的 UDP Mode 只能是 on、off 或 force: (.+)$`, "Sudoku v2 UDP Mode must be on, off or force: $1", [9]string{
			"Sudoku v2 的 UDP Mode 只能是 on、off 或 force: $1", "Sudoku v2 の UDP Mode は on、off、force のいずれかにしてください: $1", "UDP Mode для Sudoku v2 должен быть on, off или force: $1",
			"UDP Mode در Sudoku v2 باید on، off یا force باشد: $1", "UDP Mode của Sudoku v2 phải là on, off hoặc force: $1", "UDP Mode de Sudoku v2 debe ser on, off o force: $1",
			"Sudoku v2 UDP Mode on, off veya force olmalıdır: $1", "UDP Mode для Sudoku v2 має бути on, off або force: $1", "UDP Mode do Sudoku v2 deve ser on, off ou force: $1"}},
		{`^Sudoku 版本只能是 1 或 2: (.+)$`, "The Sudoku version must be 1 or 2: $1", [9]string{
			"Sudoku 版本只能是 1 或 2: $1", "Sudoku のバージョンは 1 か 2 にしてください: $1", "Версия Sudoku должна быть 1 или 2: $1", "نسخهٔ Sudoku باید 1 یا 2 باشد: $1", "Phiên bản Sudoku phải là 1 hoặc 2: $1",
			"La versión de Sudoku debe ser 1 o 2: $1", "Sudoku sürümü 1 veya 2 olmalıdır: $1", "Версія Sudoku має бути 1 або 2: $1", "A versão do Sudoku deve ser 1 ou 2: $1"}},
		{`^Naive Network 只支持 tcp 和 udp: (.+)$`, "Naive Network supports only tcp and udp: $1", [9]string{
			"Naive Network 只支援 tcp 和 udp: $1", "Naive Network は tcp と udp のみ対応です: $1", "Naive Network поддерживает только tcp и udp: $1", "Naive Network فقط از tcp و udp پشتیبانی می‌کند: $1", "Naive Network chỉ hỗ trợ tcp và udp: $1",
			"Naive Network solo admite tcp y udp: $1", "Naive Network yalnızca tcp ve udp destekler: $1", "Naive Network підтримує лише tcp і udp: $1", "Naive Network aceita apenas tcp e udp: $1"}},
		{`^Naive 客户端的用户名不能为空，也不能包含冒号: (.*)$`, "A Naive client’s username must not be empty or contain a colon: $1", [9]string{
			"Naive 用戶端的使用者名稱不能為空，也不能包含冒號: $1", "Naive クライアントのユーザー名は空にできず、コロンも使えません: $1", "Имя пользователя клиента Naive не может быть пустым или содержать двоеточие: $1",
			"نام کاربری کلاینت Naive نباید خالی باشد یا دونقطه داشته باشد: $1", "Tên người dùng của máy khách Naive không được để trống hoặc chứa dấu hai chấm: $1", "El usuario de un cliente Naive no puede estar vacío ni contener dos puntos: $1",
			"Naive istemcisinin kullanıcı adı boş olamaz ve iki nokta içeremez: $1", "Ім’я користувача клієнта Naive не може бути порожнім або містити двокрапку: $1", "O usuário de um cliente Naive não pode ficar vazio nem conter dois-pontos: $1"}},
		{`^(Naive|Sudoku v2) 入口 (.+) 需要 Mihomo (\S+) 或更高版本（当前 (.*)），请先在仪表盘切换内核版本$`, "$1 inbound $2 needs Mihomo $3 or later (current: $4); switch the core version on the dashboard first", [9]string{
			"$1 入站 $2 需要 Mihomo $3 或更新版本（目前 $4），請先在儀表板切換核心版本", "$1 インバウンド $2 には Mihomo $3 以降が必要です（現在 $4）。先にダッシュボードでコアのバージョンを切り替えてください",
			"Для входящего $1 $2 нужен Mihomo $3 или новее (сейчас $4); сначала смените версию ядра на панели", "ورودی $1 $2 به Mihomo $3 یا جدیدتر نیاز دارد (فعلی: $4)؛ ابتدا نسخهٔ هسته را در داشبورد عوض کنید",
			"Inbound $1 $2 cần Mihomo $3 trở lên (hiện tại $4); hãy đổi phiên bản lõi trên bảng điều khiển trước", "La entrada $1 $2 necesita Mihomo $3 o posterior (actual: $4); cambie antes la versión del núcleo en el panel",
			"$1 girişi $2 için Mihomo $3 veya üstü gerekir (şu an $4); önce panoda çekirdek sürümünü değiştirin", "Для вхідного $1 $2 потрібен Mihomo $3 або новіший (зараз $4); спершу змініть версію ядра на панелі",
			"A entrada $1 $2 precisa do Mihomo $3 ou mais recente (atual: $4); troque antes a versão do núcleo no painel"}},
		{`^Naive 出站 (.+) 需要 Mihomo (\S+) 或更高版本（当前 (.*)），请先在仪表盘切换内核版本$`, "Naive outbound $1 needs Mihomo $2 or later (current: $3); switch the core version on the dashboard first", [9]string{
			"Naive 出站 $1 需要 Mihomo $2 或更新版本（目前 $3），請先在儀表板切換核心版本", "Naive アウトバウンド $1 には Mihomo $2 以降が必要です（現在 $3）。先にダッシュボードでコアのバージョンを切り替えてください",
			"Для исходящего Naive $1 нужен Mihomo $2 или новее (сейчас $3); сначала смените версию ядра на панели", "خروجی Naive $1 به Mihomo $2 یا جدیدتر نیاز دارد (فعلی: $3)؛ ابتدا نسخهٔ هسته را در داشبورد عوض کنید",
			"Outbound Naive $1 cần Mihomo $2 trở lên (hiện tại $3); hãy đổi phiên bản lõi trên bảng điều khiển trước", "La salida Naive $1 necesita Mihomo $2 o posterior (actual: $3); cambie antes la versión del núcleo en el panel",
			"Naive çıkışı $1 için Mihomo $2 veya üstü gerekir (şu an $3); önce panoda çekirdek sürümünü değiştirin", "Для вихідного Naive $1 потрібен Mihomo $2 або новіший (зараз $3); спершу змініть версію ядра на панелі",
			"A saída Naive $1 precisa do Mihomo $2 ou mais recente (atual: $3); troque antes a versão do núcleo no painel"}},
	})
}
