# Prizmap

Tesla'nın haritasına ZES, Trugo, Eşarj ve diğer firmaların şarj istasyonlarını ekler.

<img src="docs/harita.jpg" alt="Tesla haritasında şarj istasyonları" width="700">

- İstasyonları haritada firma logolarıyla görürsün.
- Bir istasyona dokununca gücü, kWh fiyatı ve boş yer olup olmadığı çıkar.
- "Yakındaki Şarj Yeri" listesinde bütün firmalar yer alır. Haritayı kaydırdıkça liste de yenilenir.
- Hızlı şarj istasyonuna rota oluşturduğunda araç bataryayı yolda şarja hazırlar.

Tesla'nın sistem dosyalarına dokunmaz. Aracı yeniden başlatman ekranı eski hâline döndürür.

> **Uyarı:** Bu proje Tesla'ya ait değil. Aracın ekran yazılımına müdahale ettiği için ekran donabilir veya yeniden başlayabilir, aracın garantisi de etkilenebilir. Kurarsan riski üstlenmiş olursun. Kurulumu yalnızca kendi aracında ve park hâlindeyken yap.

## Gerekenler

- Araca root yetkisiyle SSH erişimi
- 2026.2 veya daha yeni araç yazılımı

Araç yazılımın uyumlu değilse program hiçbir şeyi değiştirmeden durur. Önceki bir sürümü 2026.2.9.1 yüklü bir araçta çalıştı, diğer yazılımlarda henüz denenmedi.

## Kurulum

1. [Releases](../../releases) sayfasından `charge-bridge.tar.gz` dosyasını indirip araca kopyala:

   ```
   scp charge-bridge.tar.gz root@ARAÇ_IP:/home/
   ```

2. Araç P'deyken SSH ile bağlanıp şu komutları çalıştır:

   ```
   cd /home && tar xzf charge-bridge.tar.gz
   bash /home/charge-bridge/charge.sh start
   ```

3. İki dakika sonra durumu kontrol et:

   ```
   bash /home/charge-bridge/charge.sh status
   ```

   Çıktıda `hook in interface: yes` yazıyorsa kurulum tamamdır.

| Komut | Ne yapar |
|---|---|
| `charge.sh start` | Kurar ve başlatır |
| `charge.sh status` | Çalışıp çalışmadığını gösterir |
| `charge.sh remove` | Kaldırır |

**Araç yeniden başlarsa** `start` komutunu bir daha çalıştır, program kendi kendine açılmaz.

**Güncellemek için** yeni paketi eskisinin üstüne aç, ekranı yeniden başlat ve `start` komutunu çalıştır.

**Dikkat:** Program çalışırken `xpin exceptions list` komutunu kullanma ve `/sys/kernel/security/xpin/exceptions` dosyasını açma, sistem çökebilir. `xpin exceptions clear` komutunu da kullanma, aracın kendi izinlerini siler.

## Nasıl çalışır

| Dosya | Görevi |
|---|---|
| `charge-bridge` | İstasyon, fiyat ve doluluk bilgilerini indirir |
| `charge-inject` | `charge-hook.so` dosyasını çalışan arayüze (`QtCar`) yükler (`ptrace` + `dlopen`) |
| `charge-hook.so` | İstasyonları haritaya ekler |
| `charge.sh` | Kurulum ve kaldırma komutları |
| `config.json` | Ayarlar |
| `epdk_list.json`, `epdk_seed.json`, `ocm.json` | Paketle birlikte gelen istasyon ve fiyat verileri |
| `logos.json`, `charge_logos/` | Firma logoları |

Bu dosyalar `charge-bridge/` klasöründe. Programların kaynak kodu ise `src/` içinde:

| Klasör | Program |
|---|---|
| `src/hook/hook.cpp` | `charge-hook.so` |
| `src/hook/inject.c` | `charge-inject` |
| `src/bridge/` | `charge-bridge` |

`charge-hook.so` dosyası `mount --bind` ile `/usr/tesla/UI/apps/ChargeBridge/` klasörüne bağlanır. XPin'de yalnızca bu paketin dosyalarına izin verilir.

### Kaynaktan derleme

Docker ve Go 1.24 veya daha yenisi gerekir:

```
src/build.sh
```

Komut, programları `charge-bridge/` klasörüne derler ve `charge-bridge.tar.gz` paketini hazırlar.

<details>
<summary>Kullanılan arayüz fonksiyonları</summary>

Adresler `libQtCarGUI.so.1.0.0` dosyasından alındı, yalnızca bilgi amaçlıdır. Program fonksiyonları adlarıyla bulur.

| Fonksiyon | 2026.2.9.1 | Ne için |
|---|---|---|
| `CachedKnownPlacesList::deserialize` | `0x32e11a0` | İstasyonlarımızı listeye ekler |
| `ChargerUsabilityModel::updateStatusForIDs` | `0x3367b20` | Eklediğimiz istasyonların Tesla'ya sorulmasını önler |
| `ChargerUsabilityModel::requestData` | `0x33687d0` | Doluluk ve fiyatı dakikada bir yeniler |
| `DestinationChargerAvailabilityMarker::updateAvailability` | `0x335fb60` | Pinin hangi istasyona ait olduğunu bulur |
| `DestinationChargerAvailabilityMarker::draw` | `0x335de90` | Pine logo çizer |
| `DestinationChargerAvailabilityMarker::drawSelected` | `0x335e710` | Seçili pine logo çizer |
| `NativeMapView::dragged` | `0x3395640` | Haritanın elle kaydırıldığını anlar |
| `NativeMapView::mapReleased` | `0x338c260` | Parmağını kaldırdıktan 1,6 saniye sonra listeyi yeniletir |
| `LocationSearchController::setSearchCenterByTrackingMode` | `0x2fa6c40` | Arama denetleyicisini bulur |
| `LocationSearchController::chargerSearch` | `0x2fa8d60` | Kaydırdığın bölgede yeniden arama yapar |
| `NavigationWindow::fitLocationsForChargerSearch` | `0x31b9c40` | Liste yenilenirken haritanın yakınlaşmasını önler |
| `NativeMapView::setVisualCenter` | `0x3394490` | Liste yenilenirken haritanın kaymasını önler |

Doğrudan çağrılan fonksiyonlar:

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
- [Open Charge Map](https://openchargemap.org) ve katkıcıları, [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Yalnızca gereken alanlar pakete eklendi.
- [NDW](https://opendata.ndw.nu): Hollanda istasyonları

Firma adları ve logoları sahiplerine aittir, yalnızca istasyonları ayırt etmek için kullanılır. Tesla, Tesla, Inc. şirketinin tescilli markasıdır.

## Lisans

Kod [MIT lisansıyla](LICENSE) yayımlanır. İstasyon verileri ve firma logoları bu lisansın kapsamında değildir.
