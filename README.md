# Prizmap

ZES, Trugo, Eşarj gibi firmaların Türkiye'deki şarj istasyonlarını Tesla'nın kendi haritasında gösterir.

<img src="docs/harita.jpg" alt="Tesla haritasında firma logolu şarj istasyonları ve yakındaki şarj listesi" width="700">

*Emülatör görüntüsü*

- İstasyonlar haritada firma logosuyla görünür. Gücü, kWh fiyatı ve o an boş olup olmadığı da yazar.
- Hızlı şarj istasyonuna rota oluşturduğunda araç bataryayı şarja hazırlar (ön koşullandırma).
- "Yakındaki Şarj Yeri" listesinde bütün firmalar çıkar. Haritayı kaydırınca liste baktığın bölgeye göre yenilenir.

Tesla'nın sistem dosyalarına dokunmaz. Aracı yeniden başlattığında ekran eski hâline döner.

> **Uyarı:** Bu resmî bir Tesla ürünü değil. Aracın ekran yazılımına müdahale ettiği için ekran donabilir ya da yeniden başlayabilir, garantin de etkilenebilir. Riski sana ait. Yalnızca kendi aracına ve araç park hâlindeyken kur.

## Gerekenler

- Araçta root SSH erişimi
- 2026.2 veya daha yeni araç yazılımı

Program açılırken ihtiyaç duyduğu fonksiyonların araçta olup olmadığına bakar. Eksik varsa hiçbir şeyi değiştirmez, istasyonlar da görünmez. Önceki bir sürümü araçta 2026.2.9.1 ile, bu sürümü emülatörde daha yeni bir yazılımla denedik. Diğer yazılım sürümlerini denemedik.

## Kurulum

1. [Releases](../../releases) sayfasından `charge-bridge.tar.gz` dosyasını indir ve araca kopyala:

   ```
   scp charge-bridge.tar.gz root@ARAÇ_IP:/home/
   ```

2. Araç P'deyken SSH ile bağlan ve şunları çalıştır:

   ```
   cd /home && tar xzf charge-bridge.tar.gz
   bash /home/charge-bridge/charge.sh start
   ```

3. İki dakika bekleyip kontrol et. `hook in interface: yes` yazıyorsa çalışıyordur:

   ```
   bash /home/charge-bridge/charge.sh status
   ```

| Komut | Ne yapar |
|---|---|
| `charge.sh start` | Kurar ve başlatır |
| `charge.sh status` | Durumu gösterir, hiçbir şeyi değiştirmez |
| `charge.sh remove` | Kaldırır |

**Araç yeniden başladığında** program kendiliğinden açılmaz, `start` komutunu tekrar çalıştırman gerekir.

**Güncelleme:** Yeni paketi eskisinin üstüne aç, ekranı yeniden başlat ve `start` komutunu çalıştır. Eskisini kaldırmana gerek yok.

**Dikkat:** Paket çalışırken `xpin exceptions list` çalıştırma ve `/sys/kernel/security/xpin/exceptions` dosyasını okuma. Sistem çökebilir ve ekran yeniden başlar. `xpin exceptions clear` komutunu da kullanma, aracın kendi izinlerini de siler.

## Nasıl çalışır

| Dosya | Görevi |
|---|---|
| `charge-bridge` | İstasyon, fiyat ve doluluk bilgilerini indirip araca kaydeder |
| `charge-inject` | `charge-hook.so` dosyasını çalışan arayüze (`QtCar`) `ptrace` + `dlopen` ile yükler |
| `charge-hook.so` | Arayüzün harita fonksiyonlarına bağlanır |
| `charge.sh` | Kurar, durumu gösterir, kaldırır |
| `config.json` | Ayarlar |
| `epdk_list.json`, `epdk_seed.json`, `ocm.json` | Paketle birlikte gelen istasyon ve fiyat verileri |
| `logos.json`, `charge_logos/` | Firma logoları |

Bu dosyalar `charge-bridge/` klasöründe. Programların kaynak kodu ise `src/` içinde:

| Klasör | Program |
|---|---|
| `src/hook/hook.cpp` | `charge-hook.so` |
| `src/hook/inject.c` | `charge-inject` |
| `src/bridge/` | `charge-bridge` |

`charge-hook.so`, `mount --bind` ile `/usr/tesla/UI/apps/ChargeBridge/` altında gösterilir. XPin'e yalnızca bu paketin dosyaları için istisna eklenir.

### Kaynaktan derleme

Docker ve Go 1.24 veya daha yenisi gerekir:

```
src/build.sh
```

Derlenen programlar `charge-bridge/` klasörüne yazılır, `charge-bridge.tar.gz` de yeniden oluşturulur.

<details>
<summary>Bağlanılan fonksiyonlar</summary>

Adresler `libQtCarGUI.so.1.0.0` dosyasına ait ve yalnızca bilgi için. Program fonksiyonları çalışırken adlarıyla bulur.

| Fonksiyon | 2026.2.9.1 | Ne için |
|---|---|---|
| `CachedKnownPlacesList::deserialize` | `0x32e11a0` | İstasyonlarımızı listeye ekler |
| `ChargerUsabilityModel::updateStatusForIDs` | `0x3367b20` | Eklediğimiz istasyonların Tesla'ya sorulmasını önler |
| `ChargerUsabilityModel::requestData` | `0x33687d0` | Doluluk ve fiyatı dakikada bir yeniler |
| `DestinationChargerAvailabilityMarker::updateAvailability` | `0x335fb60` | Pinin hangi istasyona ait olduğunu bulur |
| `DestinationChargerAvailabilityMarker::draw` | `0x335de90` | Pine logo çizer |
| `DestinationChargerAvailabilityMarker::drawSelected` | `0x335e710` | Seçili pine logo çizer |
| `NativeMapView::dragged` | `0x3395640` | Haritanın elle kaydırıldığını anlar |
| `NativeMapView::mapReleased` | `0x338c260` | Parmak kalkınca yenilemeyi 1,6 sn sonraya kurar |
| `LocationSearchController::setSearchCenterByTrackingMode` | `0x2fa6c40` | Arama denetleyicisini bulur |
| `LocationSearchController::chargerSearch` | `0x2fa8d60` | Süre dolunca kaydırılan bölgeyi aratır |
| `NavigationWindow::fitLocationsForChargerSearch` | `0x31b9c40` | Bu yenilemede haritanın kendi kendine yakınlaşmasını önler |
| `NativeMapView::setVisualCenter` | `0x3394490` | Bu yenilemede haritanın geri kaymasını önler |

Hook'un çağırdığı fonksiyonlar:

| Fonksiyon | 2026.2.9.1 |
|---|---|
| `CachedKnownPlacesList::load` | `0x32d6e80` |
| `ChargerUsabilityModel::parseResponse` | `0x3368890` |
| `ChargerUsabilityModel::instance` | `0x3367040` |
| `DestinationChargersList::instance` | `0x3247ec0` |
| `LocationSearchController::redoSearch` | `0x2fac180` |
| `LocationSearchController::isVisible` | `0x2fa1710` |

</details>

## Veri kaynakları

- [EPDK](https://www.epdk.gov.tr): istasyon, fiyat ve doluluk
- [Open Charge Map](https://openchargemap.org) ve katkıcıları, [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Verinin yalnızca kullandığımız kısmı pakette.
- [NDW](https://opendata.ndw.nu): Hollanda istasyonları

Firma adları ve logoları kendi sahiplerine aittir, burada yalnızca istasyonları ayırt etmek için kullanılıyor. Tesla, Tesla, Inc. şirketinin markasıdır. Bu projenin Tesla ile bir bağlantısı yok.

## Lisans

Kod [MIT](LICENSE) lisansıyla paylaşılıyor. İstasyon verileri ve firma logoları bu lisansın dışında, onlar için kendi kaynaklarının koşulları geçerli.
