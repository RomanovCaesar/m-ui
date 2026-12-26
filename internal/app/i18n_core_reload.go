package app

// Server messages of applying the configuration to a running core.
//
// Order: en, zh-TW, ja, ru, fa, vi, es, tr, uk, pt-BR.
var coreReloadMessages = map[string][10]string{
	"应用配置失败": {"Applying the configuration failed", "套用設定失敗", "設定を適用できませんでした", "Не удалось применить конфигурацию", "اعمال پیکربندی ناموفق بود", "Áp dụng cấu hình thất bại", "No se pudo aplicar la configuración", "Yapılandırma uygulanamadı", "Не вдалося застосувати конфігурацію", "Falha ao aplicar a configuração"},
	"配置已热加载，未改动的入站不受影响": {"Configuration reloaded; unchanged inbounds keep running", "設定已熱載入，未變更的入站不受影響", "設定を再読み込みしました。変更のないインバウンドはそのまま動作します", "Конфигурация перезагружена; неизменённые входы продолжают работать", "پیکربندی دوباره بارگذاری شد؛ ورودی‌های بدون تغییر به کار ادامه می‌دهند", "Đã nạp lại cấu hình; các inbound không đổi vẫn hoạt động", "Configuración recargada; las entradas sin cambios siguen funcionando", "Yapılandırma yeniden yüklendi; değişmeyen girişler çalışmaya devam ediyor", "Конфігурацію перезавантажено; незмінені входи працюють далі", "Configuração recarregada; as entradas inalteradas continuam funcionando"},
	"已保存，目标面板会自动应用":     {"Saved; the target panel applies it automatically", "已儲存，目標面板會自動套用", "保存しました。同期先のパネルが自動で適用します", "Сохранено; целевая панель применит это автоматически", "ذخیره شد؛ پنل مقصد آن را خودکار اعمال می‌کند", "Đã lưu; bảng điều khiển đích tự động áp dụng", "Guardado; el panel de destino lo aplica automáticamente", "Kaydedildi; hedef panel otomatik uygular", "Збережено; цільова панель застосує це автоматично", "Salvo; o painel de destino aplica automaticamente"},
}

var coreReloadPatterns = []serverMessagePattern{
	{`^Mihomo 意外退出，(\d+) 秒后自动重新启动$`, "Mihomo exited unexpectedly; starting it again in $1 s", [9]string{"Mihomo 意外結束，$1 秒後自動重新啟動", "Mihomo が予期せず終了しました。$1 秒後に自動で再起動します", "Mihomo неожиданно завершился; повторный запуск через $1 с", "Mihomo ناگهانی خارج شد؛ $1 ثانیهٔ دیگر دوباره اجرا می‌شود", "Mihomo thoát đột ngột; tự khởi động lại sau $1 giây", "Mihomo se cerró de forma inesperada; se inicia de nuevo en $1 s", "Mihomo beklenmedik şekilde kapandı; $1 sn sonra yeniden başlatılacak", "Mihomo неочікувано завершився; повторний запуск через $1 с", "O Mihomo encerrou inesperadamente; reiniciando em $1 s"}},
	{`^端口 (.+) 无法监听，可能已被其他程序占用$`, "Cannot listen on port $1; another program may be using it", [9]string{"連接埠 $1 無法監聽，可能已被其他程式占用", "ポート $1 で待ち受けできません。ほかのプログラムが使用している可能性があります", "Не удалось открыть порт $1; возможно, его занимает другая программа", "گوش دادن روی پورت $1 ممکن نیست؛ شاید برنامهٔ دیگری از آن استفاده می‌کند", "Không thể lắng nghe cổng $1; có thể chương trình khác đang dùng", "No se puede escuchar en el puerto $1; quizá lo use otro programa", "$1 portu dinlenemiyor; başka bir program kullanıyor olabilir", "Не вдалося відкрити порт $1; можливо, його використовує інша програма", "Não foi possível escutar na porta $1; outro programa pode estar usando-a"}},
}

func init() {
	registerServerMessages(coreReloadMessages, coreReloadPatterns)
}
