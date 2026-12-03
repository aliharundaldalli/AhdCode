# Mobil (Android ve iOS) — v3.0 geliştirmesi

[English](MOBILE.md) · [Türkçe]

[README'ye dön](../README.md) · [CLI](CLI_TR.md) · [GUI](GUI_TR.md) · [Paketleme](PACKAGING_TR.md)

**Durum: `feature/v3.0-mobile` dalında geliştiriliyor.** GUI Window'u ya da
Graphics Canvas'ı olan bir AhdCode programı hata ayıklama ya da yayın
Android APK'sı veya App Bundle'ı olarak paketlenebilir; CI onu bir x86_64
emülatöründe çalıştırır. iOS uygulamaları macOS'ta iOS Simülatörü ve
iPhone/iPad için derlenir (bkz. [iOS](#ios)). Neyin doğrulandığı ve neyin
doğrulanmadığı sayfanın sonunda ve [Phase 3 QA raporunda](qa/v3.0/phase-3.md)
yazar; bir telefon derlemesine güvenmeden önce okuyun.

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

### Hata ayıklama ve yayın paketleri

`--release` olmadan paket bir **hata ayıklama** paketidir: hata ayıklanabilir,
Android hata ayıklama anahtarıyla imzalanır (`~/.android/debug.keystore`;
yoksa Android araçlarının yaptığı gibi `keytool` ile oluşturulur) ve kendi
cihazlarınızda test içindir. Mağazada yayımlanamaz.

`--release` ile Google Play ya da kendi dağıtımınız için bir **yayın**
paketidir:

```bash
export AHDCODE_ANDROID_KEYSTORE_PASSWORD='...'   # yalnızca ortamdan okunur
ahdcode package notes.ahd --target android-arm64 --release \
  --keystore ~/keys/notes-upload.p12 --key-alias upload --version-code 3 --version-name 1.2
```

| | Hata ayıklama | Yayın |
| --- | --- | --- |
| İmzalayan | Android hata ayıklama anahtarı | sizin anahtarınız (`--keystore`, `--key-alias`) |
| `android:debuggable` | `true` | `false` (adb, `run-as` ile dosyalarını okuyamaz) |
| Test kancaları, iz anahtarı | yalnızca test derlemelerinde | asla; bunlarla yayın reddedilir |
| Biçimler | APK | APK ya da `--format aab` ile App Bundle |

İmzalama kuralları:

- Keystore parolası `AHDCODE_ANDROID_KEYSTORE_PASSWORD`'dan, anahtar parolası
  `AHDCODE_ANDROID_KEY_PASSWORD`'dan okunur (verilmezse keystore parolası
  kullanılır). Parolalar ne AhdCode'a ne imzalama araçlarına komut satırı
  argümanı olarak verilir; kabuk geçmişinde ve süreç listelerinde görünmez.
- Keystore, takma ad ya da parola yoksa, Android hata ayıklama anahtarı ya
  da takma adı verilmişse yayın reddedilir; imzadan sonra sertifika bir
  Android hata ayıklama sertifikası çıkarsa çıktı silinir ve reddedilir.
- Keystore'u proje klasörünün ve sürüm denetiminin dışında tutun (AhdCode'un
  kendi `.gitignore`'u `*.keystore`, `*.jks`, `*.p12` ve `*.mobileprovision`
  dosyalarını yok sayar; projenize de aynısını ekleyin) ve yedekleyin: bir
  uygulama yalnızca ilk yayımlandığı anahtarla güncellenebilir. Google Play
  Uygulama İmzalama kullanılıyorsa uygulama imza anahtarını Google tutar,
  sizdeki yükleme anahtarıdır.

JDK'nın `keytool`'u ile anahtar oluşturulabilir:

```bash
keytool -genkeypair -keystore ~/keys/notes-upload.p12 -storetype PKCS12 -alias upload \
  -keyalg RSA -keysize 3072 -validity 10000 -storepass:env AHDCODE_ANDROID_KEYSTORE_PASSWORD \
  -dname "CN=Adınız, O=Kurumunuz"
```

### App Bundle

Google Play, Android App Bundle alır. `--release --format aab`
`dist/notes.aab` yazar. Bunun için Google'ın bundletool'u gerekir; Android
SDK'nın parçası değildir ve AhdCode onu ne içerir ne indirir:
`bundletool-all-<sürüm>.jar` dosyasını Google'ın GitHub'daki bundletool
sürümlerinden indirin (AhdCode CI'ı 1.18.3 kullanır) ve
`AHDCODE_BUNDLETOOL`'u yoluna ayarlayın. Paket JDK'nın `jarsigner`'ı ile
yükleme anahtarınızla imzalanır, doğrulanır ve bundletool tarafından
denetlenir; yerel kütüphaneler Google Play'in üreteceği APK'larda
sıkıştırılmadan ve 16 KiB sayfalara hizalı saklanır.

### Desteklenen mimariler ve Android sürümleri

| Hedef | ABI | Çalıştığı yer |
| --- | --- | --- |
| `android-arm64` | `arm64-v8a` | 64 bit ARM telefon ve tabletler: 2017'den beri satılan neredeyse her Android cihaz |
| `android-x64` | `x86_64` | x86-64 bilgisayarlardaki Android emülatörü, x86-64 Chromebook'lar |

32 bit ARM (`armeabi-v7a`) ve 32 bit x86 derlenmez. En düşük Android sürümü
6.0'dır (API 23); hedef SDK kurulu en yeni platformdur (CI'da API 35),
Google Play'in istediği gibi.

APK; programı, çalışma zamanını, AhdCode GUI'sini ve Ebitengine'i ABI başına
tek bir yerel kütüphanede ve küçük bir activity'de içerir. Android SDK ya da
NDK'dan hiçbir şey içermez, hiçbir izin istemez ve Android bulut
yedeklemesini kapatır (`allowBackup="false"`).

## iOS

iOS uygulamaları Xcode kurulu bir Mac'te derlenir (`ahdcode doctor mobile`
bunu bildirir); AhdCode Xcode projesi üretmez. Aynı program iki sistem için
de derlenir.

```bash
ahdcode package notes.ahd --target ios-simulator
```

bu Mac'teki iOS Simülatörü için (arm64 ve x86_64) ad hoc imzalı
`dist/notes.app` yazar; `xcrun simctl install booted dist/notes.app` ile
kurulur.

```bash
ahdcode package notes.ahd --target ios-arm64 --app-id dev.example.notes \
  --sign-identity "Apple Development: Adınız (TEAMID)" \
  --provisioning-profile ~/profiles/notes.mobileprovision
```

iPhone ve iPad için (arm64, iOS 15 ve sonrası) anahtar zincirinizdeki
kimlik ve provisioning profilinin yetkileriyle imzalı `dist/notes.ipa`
yazar; App Store için Apple Distribution kimliği ve App Store profiliyle
`--release` ekleyin (bkz. [yayın prosedürü](qa/v3.0/release-procedure.md)).
Kimlik ve profil olmadan cihaz derlemesi reddedilir: imzasız uygulama
kurulamaz. `--name`, `--app-id` (bundle kimliği: Apple'ın istediği gibi harf, rakam, tire ve nokta; varsayılan kimlikte boşluklar tire olur), `--version-code`
(`CFBundleVersion`), `--version-name` ve `--icon` Android'dekiyle aynı
anlamdadır; ikon iOS'un istediği gibi 1024 piksele ölçeklenir ve opak
yapılır.

Uygulama; iOS için derlenmiş programı (Ebitengine'in bağlama aracı onu
xcframework yapar), AhdCode'un ürettiği küçük bir Objective-C kabuğunu ve
derlenmiş ikonunu içerir; yalnızca iOS sistem kütüphanelerine bağlanır,
izin istemez ve dosyalarını cihaz yedeklerinin dışında, kendi özel
Application Support klasöründe tutar. Yayın derlemesinde iz anahtarı ve
test kancaları yoktur.

iOS kabuğunun davranışı:

- **Dokunma** Android'deki gibi sırasıyla pencere döngüsünün kuyruğuna
  ulaşır.
- **Klavye.** Odaktaki metin alanı görünmez bir UITextField (tek satırlı
  alanlar, parolalar) ya da UITextView (TextArea) üzerinden düzenlenir;
  Android'deki tek doğruluk kaynağı tasarımının aynısıdır. Birleştirilen
  metin (Japonca, Çince) metnin parçasıdır ve altı çizilidir. Parola alanı
  yeniden yazılmaya başlandığında metnini korur (iOS silerdi). Tek satırlı
  alanda Return, Enter'dır.
- **Güvenli alan.** Ekran güvenli alanın (durum çubuğu, çentik ya da Dynamic
  Island, ana ekran göstergesi) içinde ve klavyenin üstünde kalır.
- **Duraklatma ve devam** uygulamanın etkin olmaktan çıkmasını ve yeniden
  etkin olmasını izler; iOS duraklatma işleyicisine arka planda birkaç
  saniye verir.
- **Geri hareketi yok.** iOS'ta yoktur; ekranları program kapatır.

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
