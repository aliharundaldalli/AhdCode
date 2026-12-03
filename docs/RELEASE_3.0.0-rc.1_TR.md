# AhdCode v3.0.0-rc.1 — sürüm adayı

[English](RELEASE_3.0.0-rc.1.md) · [Türkçe]

**Durum: sürüm adayı, henüz yayımlanmadı.** Bu sayfa `feature/v3.0-mobile`
dalındaki adayı anlatır. Ancak sahibi etiketi onayladığında bir sürüm olur;
o zamana kadar burada yazılanların hiçbiri yayımlanmış değildir.

## Yenilikler

Aynı AhdCode programları artık telefonlarda çalışır. GUI Window'u ya da
Graphics Canvas'ı olan bir program şöyle paketlenebilir:

- **Android** uygulaması: kendi cihazlarınız için hata ayıklama APK'sı ya
  da Google Play için anahtarınızla imzalı yayın APK'sı veya App Bundle
  (`--release`, `--format aab`);
- **iOS** uygulaması: iOS Simülatörü için ya da Apple kimliğiniz ve
  provisioning profilinizle imzalı olarak iPhone ve iPad için.

Telefonda Window'lar ekran olur, dokunmak tıklamadır, ekran klavyesi metin
alanlarını düzenler (Türkçe harfler, emoji, birleştirmeli klavyeler), ekran
güvenli alanda ve klavyenin üstünde kalır, `GUI.onPause` ve `GUI.onResume`
uygulamanın arka plana gidip gelmesini izler ve dosyalar uygulamanın özel
klasöründe kalır. GUI, Graphics ve SQLite uygulamanın içinde çalışır;
yardımcı süreç başlatılmaz. Bkz. [Mobil](MOBILE_TR.md).

3.0'da ayrıca: her platformda `GUI.onPause`/`GUI.onResume` (masaüstü hiç
duraklamaz), deneysel `--inprocess` derlemesi ve
[değişiklik günlüğündeki](../CHANGELOG.md) düzeltmeler.

## Uyumluluk

- Dil değişmez; v2.12 programları eskisi gibi derlenir ve çalışır.
- Masaüstü (Windows, macOS, Linux), Web ve PWA derlemeleri v2.12'deki gibi
  davranır: v2.12'nin bütün masaüstü, Web ve veritabanı testleri bu adayda
  CI'da çalışır ve geçer.
- Mobil derlemeler AhdCode'un içermediği araçlar ister: Go 1.26+, JDK 17+,
  Android SDK ve NDK (Android), macOS'ta Xcode (iOS) ve App Bundle için
  Google'ın bundletool'u. `ahdcode doctor mobile` bunları denetler.

## Desteklenen hedefler

| Hedef | Çalıştığı yer | Doğrulama |
| --- | --- | --- |
| `android-arm64` | 64 bit ARM telefon ve tabletler, Android 6.0+ | CI'da derlenir ve incelenir; **telefonda çalıştırılmadı** |
| `android-x64` | Android emülatörü | CI'da çalıştırılır (Android 15) |
| `ios-simulator` | iOS Simülatörü (arm64, x86_64) | CI'da çalıştırılır (iOS 26.2) |
| `ios-arm64` | iPhone ve iPad, iOS 15+ | CI'da imzasız derlenir ve bağlanır; **cihazda çalıştırılmadı, gerçek kimlikle imzalanmadı** |

## Bilinen sorunlar

- **F3 (açık):** CI emülatöründe bir kez, milisaniyeler içinde yazılan 26
  tuşun hemen ardından bir düğmeye yapılan dokunuş uygulamaya ulaşmadı.
  Her aşaması ölçülerek aynı dizinin 42 tekrarında yeniden görülmedi.
  Araştırırken bulunan iki hata (aşağıda D12, D13) düzeltildi; D13 F3'ü de
  açıklayabilir, ancak bu kanıtlanmadı.
- **iOS Simülatöründe açılış (I4):** CI'da bir kez uygulama Simülatörde
  başlatıldıktan sonra 60 sn içinde hiçbir şey yazmadı; bu sırada
  Simülatörün kendi komutları dakikalarca yanıt vermedi; aynı Simülatördeki
  sonraki açılış çalıştı. Simülatör hizmetine bağlanır, kanıtlanmadı.
- **Gerçek cihazlarda doğrulanmadı:** ARM64 bir Android telefonda ya da
  iPhone veya iPad'de hiçbir şey çalıştırılmadı; gerçek bir kimlikle iOS
  imzalama ve mağaza gönderimi denenmedi. Bunların prosedürleri
  `docs/qa/v3.0/` altındadır.
- iOS'ta Geri hareketi yoktur: ekranları program kapatır.
- Telefonlarda çoklu dokunma hareketleri ve ekran okuyucular desteklenmez.

## Bu adayda düzeltilenler (mobil)

- **D7:** milisaniye arayla gelen tuşlarda harf kaybı ya da sıra bozulması.
- **D10:** uygulama duraklarken hâlâ birleştirilen kelimenin kaybı.
- **D12:** bir metin alanına dokunulduktan hemen sonra yazılan tuşun kaybı
  (yayın derlemelerinde de).
- **D13:** tuş girişinden sonra bütün uygulamanın %12 koyu çizilmesi.

## Güvenlik

Yayın paketleri sahibinin anahtarıyla imzalanır; AhdCode parolalarını
yalnızca ortam değişkenlerinden okur; yayında hata ayıklama anahtarı, test
kancaları ve iz anahtarları reddedilir. Uygulamalar izin istemez ve
verilerini özel tutar (Android: bulut yedeği yok, yayında hata ayıklanamaz;
iOS: Application Support, yedeklerin dışında). Ayrıntılar:
[Phase 3 QA raporu](qa/v3.0/phase-3.md#4-security-and-reliability-review).

## Son 3.0.0'dan önce

Sahibinin adımları (cihazlar, hesaplar, onay)
[RC1 hazırlık raporunda](qa/v3.0/rc1-readiness.md) listelenir.
