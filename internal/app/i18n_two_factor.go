package app

// Server messages of two-factor sign-in.
//
// Order: en, zh-TW, ja, ru, fa, vi, es, tr, uk, pt-BR.
var twoFactorMessages = map[string][10]string{
	"请输入两步验证码":                {"Enter the two-factor code", "請輸入兩步驟驗證碼", "2 段階認証コードを入力してください", "Введите код двухфакторной проверки", "کد تأیید دومرحله‌ای را وارد کنید", "Nhập mã xác thực hai bước", "Introduce el código de verificación en dos pasos", "İki adımlı doğrulama kodunu girin", "Введіть код двофакторної перевірки", "Digite o código de verificação em duas etapas"},
	"两步验证码错误":                 {"Wrong two-factor code", "兩步驟驗證碼錯誤", "2 段階認証コードが違います", "Неверный код двухфакторной проверки", "کد تأیید دومرحله‌ای اشتباه است", "Mã xác thực hai bước không đúng", "Código de verificación en dos pasos incorrecto", "İki adımlı doğrulama kodu yanlış", "Неправильний код двофакторної перевірки", "Código de verificação em duas etapas incorreto"},
	"两步验证码或恢复码":               {"Two-factor or recovery code", "兩步驟驗證碼或復原碼", "2 段階認証コードまたは復旧コード", "Код проверки или код восстановления", "کد تأیید یا کد بازیابی", "Mã xác thực hoặc mã khôi phục", "Código de verificación o de recuperación", "Doğrulama veya kurtarma kodu", "Код перевірки або код відновлення", "Código de verificação ou de recuperação"},
	"当前密码不正确":                 {"The current password is wrong", "目前密碼不正確", "現在のパスワードが違います", "Текущий пароль неверен", "گذرواژهٔ فعلی درست نیست", "Mật khẩu hiện tại không đúng", "La contraseña actual no es correcta", "Geçerli parola yanlış", "Поточний пароль неправильний", "A senha atual está incorreta"},
	"两步验证状态已变化，请刷新页面":         {"Two-factor sign-in was changed meanwhile; reload the page", "兩步驟驗證狀態已變更，請重新整理頁面", "2 段階認証の状態が変わりました。ページを再読み込みしてください", "Состояние двухфакторного входа изменилось; обновите страницу", "وضعیت ورود دومرحله‌ای تغییر کرده است؛ صفحه را تازه کنید", "Trạng thái xác thực hai bước đã thay đổi; hãy tải lại trang", "El estado de la verificación en dos pasos ha cambiado; recarga la página", "İki adımlı doğrulamanın durumu değişti; sayfayı yenileyin", "Стан двофакторного входу змінився; оновіть сторінку", "O estado da verificação em duas etapas mudou; recarregue a página"},
	"设置已超时，请重新开始":             {"The setup timed out; start again", "設定已逾時，請重新開始", "設定の有効時間が切れました。最初からやり直してください", "Время настройки истекло; начните заново", "مهلت راه‌اندازی تمام شد؛ دوباره شروع کنید", "Hết thời gian thiết lập; hãy bắt đầu lại", "La configuración ha caducado; empieza de nuevo", "Kurulum süresi doldu; yeniden başlayın", "Час налаштування вичерпано; почніть спочатку", "A configuração expirou; comece de novo"},
	"验证码不正确，请检查手机和服务器的时间是否准确": {"The code is wrong; check that the clocks of the phone and the server are right", "驗證碼不正確，請檢查手機和伺服器的時間是否準確", "コードが違います。スマートフォンとサーバーの時刻が正しいか確認してください", "Код неверен; проверьте время на телефоне и сервере", "کد درست نیست؛ ساعت گوشی و سرور را بررسی کنید", "Mã không đúng; hãy kiểm tra giờ trên điện thoại và máy chủ", "El código no es correcto; comprueba la hora del teléfono y del servidor", "Kod yanlış; telefonun ve sunucunun saatini denetleyin", "Код неправильний; перевірте час на телефоні та сервері", "O código está incorreto; verifique a hora do celular e do servidor"},
}

var twoFactorPatterns = []serverMessagePattern{}

func init() {
	registerServerMessages(twoFactorMessages, twoFactorPatterns)
}
