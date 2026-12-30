# Prizmap

Türkiye'deki üçüncü taraf şarj istasyonlarını Tesla'nın kendi haritasında gösterir.

<img src="docs/harita.jpg" alt="Tesla haritasında firma logolu şarj istasyonları ve yakındaki şarj listesi" width="700">

*Emülatör görüntüsü*

- Firma logolu iğneler, güç, kWh fiyatı ve canlı boş/dolu bilgisi
- Hızlı şarj istasyonuna rota kurulunca Tesla'nın kendi batarya ön koşullandırması devreye girer
- "Yakındaki Şarj Yeri" listesinde tüm firmalar; harita elle kaydırılınca liste o bölgeye göre yenilenir

Tesla'nın sistem dosyaları değiştirilmez. Araç yeniden başlayınca her şey eski hâline döner.

> **Uyarı:** Resmî bir Tesla ürünü değildir. Root erişimi gerektirir, aracın ekran yazılımına müdahale eder; ekranın donmasına ya da yeniden başlamasına yol açabilir, garantiyi etkileyebilir. Sorumluluk kullanana aittir. Yalnızca kendi aracında ve park hâlindeyken kur.

## Gerekenler

- Araçta root SSH erişimi
- 2026.2 ve sonrası araç yazılımı

Belirli bir sürüme bağlı değildir. Yüklenirken gereken arayüz fonksiyonlarının hepsini arar; biri eksikse arayüze dokunmaz ve istasyonlar görünmez. Araçta 2026.2.9.1 ile, emülatörde daha yeni bir sürümle denendi; aradaki sürümler tek tek denenmedi.

## Kurulum

1. [Releases](../../releases) sayfasından `charge-bridge.tar.gz` dosyasını indir ve araca kopyala:

   ```
   scp charge-bridge.tar.gz root@ARAÇ_IP:/home/
   ```

2. Araç P'deyken, araçta:

   ```
   cd /home && tar xzf charge-bridge.tar.gz
   bash /home/charge-bridge/charge.sh start
   ```

3. İki dakika sonra kontrol et; `hook in interface: yes` yazmalı:

   ```
   bash /home/charge-bridge/charge.sh status
   ```

| Komut | Ne yapar |
|---|---|
| `charge.sh start` | Kurar ve başlatır |
| `charge.sh status` | Durumu gösterir, hiçbir şeyi değiştirmez |
| `charge.sh remove` | Kaldırır |

**Araç yeniden başlayınca** `start` komutunu tekrar çalıştır; kendiliğinden açılmaz.

**Güncelleme:** Yeni paketi eskisinin üstüne aç, ekranı yeniden başlat, sonra `start` çalıştır. Önce `remove` gerekmez.

**Dikkat:** Paket çalışırken `xpin exceptions list` çalıştırma ve `/sys/kernel/security/xpin/exceptions` dosyasını okuma; çekirdek çökebilir ve araç ekranı yeniden başlar. `xpin exceptions clear` ise aracın kendi izinlerini de siler.

## Nasıl çalışır

| Dosya | Görevi |
|---|---|
| `charge-bridge` | İstasyon, fiyat ve doluluğu alır, yerel dosyalara yazar |
| `charge-inject` | `charge-hook.so` dosyasını çalışan arayüze (`QtCar`) `ptrace` + `dlopen` ile yükler |
| `charge-hook.so` | Arayüzün harita fonksiyonlarına bağlanır |
| `charge.sh` | Kurar, durumu gösterir, kaldırır |
| `config.json` | Ayarlar |
| `epdk_list.json`, `epdk_seed.json`, `ocm.json` | Pakete hazır konmuş istasyon ve fiyat verisi |
| `logos.json`, `charge_logos/` | Firma logoları |

Bu dosyalar `charge-bridge/` klasöründedir. Üç programın kaynak kodu `src/` içindedir:

| Klasör | Program |
|---|---|
| `src/hook/hook.cpp` | `charge-hook.so` |
| `src/hook/inject.c` | `charge-inject` |
| `src/bridge/` | `charge-bridge` |

`charge-hook.so`, `mount --bind` ile `/usr/tesla/UI/apps/ChargeBridge/` altında gösterilir. XPin'e yalnızca bu paketin dosyaları için istisna eklenir.

### Kaynaktan derleme

Docker ve Go 1.24 ya da üstü gerekir:

```
src/build.sh
```

Programları `charge-bridge/` klasörüne derler ve `charge-bridge.tar.gz` arşivini yeniden oluşturur.

<details>
<summary>Bağlanılan fonksiyonlar</summary>

Adresler `libQtCarGUI.so.1.0.0` içindir ve yalnızca bilgi amaçlıdır; fonksiyonlar çalışma anında adlarıyla bulunur.

| Fonksiyon | 2026.2.9.1 | Ne için |
|---|---|---|
| `CachedKnownPlacesList::deserialize` | `0x32e11a0` | İstasyonlarımızı listeye ekler |
| `ChargerUsabilityModel::updateStatusForIDs` | `0x3367b20` | Bizim istasyonları Tesla'ya sormaz |
| `ChargerUsabilityModel::requestData` | `0x33687d0` | Dakikada bir doluluk ve fiyatı yeniler |
| `DestinationChargerAvailabilityMarker::updateAvailability` | `0x335fb60` | Pinin istasyonunu belirler |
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
- [Open Charge Map](https://openchargemap.org) ve katkıcıları, [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/); yalnızca kullanılan alanlar alındı
- [NDW](https://opendata.ndw.nu): Hollanda istasyonları

Firma adları ve logoları sahiplerinin markasıdır, yalnızca istasyonu tanıtmak için kullanılır. Tesla, Tesla, Inc.'in markasıdır; bu projenin Tesla ile bağı yoktur.

## Lisans

Kod [MIT](LICENSE) lisanslıdır. İstasyon verileri ve firma logoları bu lisansa dahil değildir, kendi kaynaklarının koşullarına tabidir.
