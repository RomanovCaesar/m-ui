package app

// Server messages of the per-client IP limit.
//
// Order: en, zh-TW, ja, ru, fa, vi, es, tr, uk, pt-BR.
var ipLimitMessages = map[string][10]string{
	"信任地址无效": {"Invalid trusted address", "信任位址無效", "信頼するアドレスが無効です", "Неверный доверенный адрес", "نشانی مورد اعتماد نامعتبر است", "Địa chỉ tin cậy không hợp lệ", "Dirección de confianza no válida", "Güvenilen adres geçersiz", "Неправильна довірена адреса", "Endereço confiável inválido"},
}

var ipLimitPatterns = []serverMessagePattern{
	{`^IP 数限制必须在 0-(\d+) 之间$`, "The IP limit must be between 0 and $1", [9]string{"IP 數限制必須在 0-$1 之間", "IP 数の上限は 0〜$1 で指定してください", "Лимит IP должен быть от 0 до $1", "محدودیت IP باید بین 0 و $1 باشد", "Giới hạn IP phải từ 0 đến $1", "El límite de IP debe estar entre 0 y $1", "IP sınırı 0 ile $1 arasında olmalıdır", "Ліміт IP має бути від 0 до $1", "O limite de IP deve estar entre 0 e $1"}},
	{`^客户端 (.+) 的在线 IP 超过限制（(\d+)），新 IP 暂时无法连接$`, "Client $1 is over its limit of $2 online IPs; new IPs cannot connect for now", [9]string{"用戶端 $1 的線上 IP 超過限制（$2），新 IP 暫時無法連線", "クライアント $1 の接続元 IP が上限（$2）を超えたため、新しい IP は当面接続できません", "Клиент $1 превысил лимит IP ($2); новые IP пока не могут подключиться", "کلاینت $1 از محدودیت $2 نشانی IP هم‌زمان گذشت؛ IPهای تازه فعلاً نمی‌توانند وصل شوند", "Máy khách $1 vượt giới hạn $2 IP trực tuyến; IP mới tạm thời không thể kết nối", "El cliente $1 supera su límite de $2 IP en línea; las IP nuevas no pueden conectarse por ahora", "$1 istemcisi $2 çevrimiçi IP sınırını aştı; yeni IP'ler şimdilik bağlanamaz", "Клієнт $1 перевищив ліміт IP ($2); нові IP поки не можуть підключитися", "O cliente $1 passou do limite de $2 IPs online; novos IPs não podem se conectar por enquanto"}},
}

func init() {
	registerServerMessages(ipLimitMessages, ipLimitPatterns)
}
