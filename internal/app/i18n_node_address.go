package app

// Server messages of the node address and port.
//
// Order: en, zh-TW, ja, ru, fa, vi, es, tr, uk, pt-BR.
func init() {
	registerServerMessages(map[string][10]string{
		"节点地址只能填 IP 或域名，不要带协议、端口或路径":   {"The node address must be an IP address or a domain name, without protocol, port or path", "節點位址只能填 IP 或網域，不要帶協定、連接埠或路徑", "ノードのアドレスには IP またはドメイン名だけを入力してください。プロトコル、ポート、パスは不要です", "Адрес узла — это IP или домен без протокола, порта и пути", "نشانی گره باید IP یا نام دامنه باشد، بدون پروتکل، پورت یا مسیر", "Địa chỉ nút phải là IP hoặc tên miền, không kèm giao thức, cổng hay đường dẫn", "La dirección del nodo debe ser una IP o un dominio, sin protocolo, puerto ni ruta", "Düğüm adresi protokol, port ve yol içermeyen bir IP veya alan adı olmalıdır", "Адреса вузла — це IP або домен без протоколу, порту та шляху", "O endereço do nó deve ser um IP ou domínio, sem protocolo, porta ou caminho"},
		"节点端口必须在 1-65535 之间，留空则使用监听端口": {"The node port must be between 1 and 65535; leave it blank to use the listening port", "節點連接埠必須在 1-65535 之間，留空則使用監聽連接埠", "ノードのポートは 1～65535 で指定してください。空欄なら待ち受けポートを使います", "Порт узла должен быть от 1 до 65535; пусто — порт прослушивания", "پورت گره باید بین ۱ تا ۶۵۵۳۵ باشد؛ خالی یعنی پورت شنود", "Cổng nút phải từ 1 đến 65535; để trống để dùng cổng lắng nghe", "El puerto del nodo debe estar entre 1 y 65535; en blanco se usa el de escucha", "Düğüm portu 1-65535 arasında olmalıdır; boşsa dinleme portu kullanılır", "Порт вузла має бути від 1 до 65535; порожньо — порт прослуховування", "A porta do nó deve estar entre 1 e 65535; em branco usa a porta de escuta"},
	}, nil)
}
