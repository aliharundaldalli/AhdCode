# Mobil (Android) — v3.0 geliştirmesi

[English](MOBILE.md) · [Türkçe]

[README'ye dön](../README.md) · [CLI](CLI_TR.md) · [GUI](GUI_TR.md) · [Paketleme](PACKAGING_TR.md)

**Durum: `feature/v3.0-mobile` dalında geliştiriliyor.** GUI Window'u ya da
Graphics Canvas'ı olan bir AhdCode programı Android APK'sı olarak
paketlenebilir; CI onu bir x86_64 emülatöründe çalıştırır. iOS henüz yoktur.
Neyin doğrulandığı ve neyin doğrulanmadığı sayfanın sonundadır; bir telefon
derlemesine güvenmeden önce okuyun.

## Gerekenler

Android derlemeleri AhdCode'un içermediği ve kurmadığı araçlar ister:

- Go 1.26 veya sonrası (AhdCode'un derlediği Go),
- JDK 17 veya sonrası (`javac`, `keytool`),
- `platform-tools`, bir platform (ör. `platforms;android-35`) ve `build-tools`
  (ör. `build-tools;35.0.0`) ile Android SDK,
- Android NDK (ör. `ndk;28.2.13676358`).

Android SDK ve NDK Google'ındır ve
[Android Software Development Kit License Agreement](https://developer.android.com/studio/terms)
altındadır. Kurmak bu sözleşmeyi kabul etmek demektir; karar sizindir.
`tooling/android/install_sdk.sh <klasör>` yalnızca yukarıdaki paketleri kurar
ve herhangi biri `android-sdk-license` dışında bir lisans isterse durur.
`ANDROID_HOME`'u SDK klasörüne ayarlayın ve kontrol edin:

```bash
ahdcode doctor mobile
```

İlk Android derlemesi Ebitengine'in bağlama aracını (`ebitenmobile`,
Ebitengine v2.10.2) ve gomobile'ını Go modül vekili üzerinden indirir; Go'nun
sağlama toplamı veritabanıyla doğrulanır. Masaüstü derlemeleri çevrimdışı
kalır.

## Paketleme

```bash
ahdcode package notes.ahd --target android-arm64
```

64 bit ARM telefonlar için `dist/notes.apk` yazar. `--target android-x64`
x86_64 emülatörü için derler; `--target android-arm64,android-x64` ikisini
tek APK'ya koyar, cihaz kendi mimarisini seçer.

| Seçenek | Varsayılan | Anlamı |
| --- | --- | --- |
| `--name` | giriş dosyasının adı | başlatıcıdaki ad ve APK dosya adı |
| `--app-id` | `dev.ahdcode.app.<ad>` | uygulama kimliği; güncellemelerde aynı kalmalıdır |
| `--version-code` | 1 | Android'in güncellemede karşılaştırdığı tam sayı sürüm |
| `--version-name` | `1.0` | kişilere gösterilen sürüm |
| `--icon` | AhdCode ikonu | PNG başlatıcı ikonu |
| `--output` / `-o` | `dist` | çıktı klasörü |

APK, Android hata ayıklama anahtarıyla imzalanır (`~/.android/debug.keystore`;
yoksa Android araçlarının yaptığı gibi `keytool` ile oluşturulur). Hata
ayıklama imzalı APK kendi cihazlarınızda test içindir; mağazada
yayımlanamaz. Yayın imzası ve App Bundle (`.aab`) sonraki iştir.

APK; programı, çalışma zamanını, AhdCode GUI'sini ve Ebitengine'i ABI başına
tek bir yerel kütüphanede ve küçük bir activity'de içerir. Android SDK ya da
NDK'dan hiçbir şey içermez, hiçbir izin istemez ve Android bulut
yedeklemesini kapatır (`allowBackup="false"`).

## Program telefonda nasıl davranır

Dil değişmez. Aynı program masaüstü ve Android için derlenir.

- **Pencereler ekrandır.** Açık her Window, diyalog ya da Canvas bir
  ekrandır; en son açılan gösterilir ve girdiyi alır, diğerleri durumlarıyla
  altında açık kalır. Üstteki kapatılınca (programdan ya da sistemin Geri
  hareketiyle) alttaki görünür. Son ekranda Geri, masaüstünde pencereyi
  kapatmak gibi onu kapatır; program bitince uygulama da biter.
- **Boyut.** Window ekranı doldurur; `width` ve `height` yalnızca bir
  ipucudur. Canvas boyutunu ve oranını korur, sığacak biçimde ölçeklenir.
- **Güvenli alan.** Durum çubuğu, gezinme çubuğu, ekran çentiği ya da ekran
  klavyesi altına hiçbir şey çizilmez.
- **Dokunma.** Dokunmak tıklamadır, parmağı sürüklemek sürüklemedir, üzerine
  gelme (hover) yoktur. Yalnızca ilk parmak sayılır. Her dokunuş sırasıyla
  iletilir; ne kadar kısa olursa olsun hiçbir dokunuş kaybolmaz, uzun basış
  parmak kalktığı ana kadar sürer; Button parmak kalkınca tıklanır.
- **Klavye.** TextInput, PasswordInput ya da TextArea'ya dokunmak telefonun
  ekran klavyesini açar ve ekran klavyenin üstüne yeniden yerleşir. Alan
  odaktayken metnini görünmez bir Android metin alanı tutar; klavye onu
  herhangi bir Android metin alanını düzenlediği gibi düzenler ve alan her
  değişiklikten sonra o metin alanında ne varsa tam olarak onu gösterir.
  Yazma, silme, klavyenin düzeltmeleri ve birleştirilen metin (metnin
  parçasıdır; klavye birleştirirken altı çizili gösterilir) tuşlar ne kadar hızlı gelirse gelsin alana
  sırasıyla ulaşır. Odak değişince klavyenin birleştirmekte olduğu metin
  korunur. Klavyeyi kapatmak (Geri) alanın odağını alır, ekranı kapatmaz.
  Donanım klavyesi de yazar. TextArea birleştirilen metni alt çizgisiz
  gösterir. PasswordInput klavyeye bir parola tuttuğunu bildirir;
  klavye ondan öğrenmez ve öneri sunmaz. Program, düzenlenmekte olan bir
  alanın metnini değiştirirse masaüstünde olduğu gibi programın metni geçer.
- **Duraklatma ve devam.** `GUI.onPause` ve `GUI.onResume`, uygulama arka
  plana gidip geri geldiğinde çalışır (bkz.
  [GUI](GUI_TR.md)). Duraklatma işleyicisinde kaydedin ya da commit edin:
  Android duraklatılmış bir uygulamayı haber vermeden sonlandırabilir; o
  zaman uygulama baştan başlar.
- **Dosyalar.** Çalışma klasörü uygulamanın özel dosya klasörüdür; böylece
  `SQLite.open("notes.db")` veritabanını orada tutar; geçici dosyalar önbellek
  klasörüne gider. Diğer uygulamalar bunları okuyamaz.
- **Çıktı.** `write`, cihaz günlüğüne `GoLog` etiketiyle gider
  (`adb logcat -s GoLog`).
- **Modüller.** Yalnızca programın içinde çalışan modüller vardır: GUI,
  Graphics, SQLite ve yardımcı gerektirmeyen her şey. Plot, Numeric'in
  yardımcıya dayanan işlemleri ya da Latex/PDF kullanan program paketlenirken
  reddedilir.

## Testlerin kontrol ettikleri

Aşağıdaki her kontrol, dalın her commit'inde CI'da çalışan bir testtir;
hangi commit'in hangi testi geçtiği
[Phase 2 QA raporunda](qa/v3.0/phase-2.md) kayıtlıdır.

| Kontrol | Test |
| --- | --- |
| APK bir AArch64 ve bir x86-64 kütüphanesi içerir; her biri yalnızca Android sistem kütüphanelerine ihtiyaç duyar, 16 KiB sayfalara hizalıdır, sıkıştırılmadan ve sayfa hizalı saklanır; manifest, imza ve hizalama doğrulanır | `TestAndroidAPKContents` |
| GUI programı başlar, dokunuşlar güvenli alan içindeki doğru kontrollere ulaşır, art arda hızlı dokunuşlar ve uzun basış doğru sayıda tıklar, Home ve geri dönüş birer kez duraklatır ve devam ettirir, Geri önce ikinci ekranı sonra programı kapatır, uygulama biter | `TestAndroidDeviceGUI` (x86_64 emülatör, Android 15) |
| Canvas oranını korur; dokunuşlar Canvas koordinatlarını bildirir, art arda beş dokunuş ve arka plandan dönüşten sonra da | `TestAndroidDeviceCanvas` |
| Ekran klavyesi açılır ve ekran üstüne yerleşir; yazma, silme, Türkçe harfler, emoji, birleştirilen metin; odak başka alana geçince birleştirilen metin korunur; Geri yalnızca klavyeyi kapatır; metin döndürme ve arka plan sonrasında korunur; birkaç milisaniye arayla yazılan 26 harf ve silinen 28 karakterde kayıp ya da sıra bozulması yoktur | `TestAndroidDeviceKeyboard` |
| SQLite'a commit edilen satırlar sürecin öldürülmesinden sonra kalır | `TestAndroidDeviceSQLite` |

## Henüz doğrulanmayanlar

- ARM64 bir telefonda ya da ARM64 emülatörde çalıştırma yok: ARM64
  kütüphanesi yalnızca incelemeyle kontrol edilir. Barındırılan CI
  makineleri ARM64 emülatörü çalıştıramaz (bkz. QA raporu);
  [telefon prosedürü](qa/v3.0/android-device-procedure.md) aynı testleri
  gerçek bir telefonda çalıştırır.
- CI emülatöründekinden başka Android sürümlerinde çalıştırma yok.
- Gerçek klavyelerin kendi davranışı (Türkçe düzenler, birleştirmeli
  klavyeler) telefon prosedürünün elle kontrolleriyle kapsanır; CI Türkçe
  harfleri, emojiyi ve birleştirilen metni giriş yöntemi bağlantısı
  üzerinden gönderir.
- Çoklu dokunma hareketleri ve erişilebilirlik (ekran okuyucular) yoktur.
- iOS.
