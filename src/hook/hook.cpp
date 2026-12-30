#include <dlfcn.h>
#include <link.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#include <algorithm>
#include <atomic>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <map>
#include <mutex>
#include <string>
#include <unordered_map>
#include <vector>


namespace {

const std::string kData = "/home/tesla/.Tesla/data/";

struct Rect { double x, y, w, h; };
struct Location {
  void* table;
  double lat, lng, rest[13];
  ~Location() {}
};
struct Image {
  alignas(16) char raw[64];
  ~Image() {}
};

const std::string kPlaces = kData + "charge_stations.json", kLive = kData + "charge_live.json";
const char kGuid[] = "c4a26e00-";
const int kStaleSeconds = 15 * 60;

template <class F> F qt(const char* name) { return reinterpret_cast<F>(dlsym(RTLD_DEFAULT, name)); }

std::mutex mutex;
std::map<std::pair<long, long>, std::string> sites;
std::unordered_map<std::string, Image*> images;
std::unordered_map<const void*, Image*> markers;
time_t loaded;

struct Block { int ref, alloc, size; void* data; };
struct ListBlock { int ref, alloc, begin, end; unsigned sharable; Block* array[1]; };
struct Bytes {
  Block* d;
  explicit Bytes(const std::string& text) { qt<void (*)(void*, const char*, int)>("_ZN10QByteArrayC1EPKci")(this, text.data(), int(text.size())); }
  Bytes(const Bytes&) = delete;
  ~Bytes() { if (!__sync_sub_and_fetch(&d->ref, 1)) qt<void (*)(void*)>("_Z5qFreePv")(d); }
};
struct Text {
  Block* d;
  explicit Text(const std::string& text) { qt<void (*)(void*, const char*, int)>("_ZN7QString8fromUtf8EPKci")(this, text.data(), int(text.size())); }
  Text(const Text&) = delete;
  ~Text() { if (!__sync_sub_and_fetch(&d->ref, 1)) qt<void (*)(Block*)>("_ZN7QString4freeEPNS_4DataE")(d); }
};
struct Strings {
  ListBlock* d;
  ~Strings() { qt<void (*)(void*)>("_ZN5QListI7QStringED1Ev")(this); }
};
struct Places {
  void* d;
  ~Places() {}
};

std::atomic<time_t> placesLoaded{0};
time_t liveLoaded;

time_t modified(const std::string& path) {
  struct stat info;
  return stat(path.c_str(), &info) ? 0 : info.st_mtime;
}

std::string read(const std::string& path) {
  std::string out;
  FILE* file = fopen(path.c_str(), "r");
  if (!file) return out;
  char buffer[65536];
  for (size_t n; (n = fread(buffer, 1, sizeof buffer, file)) > 0;) out.append(buffer, n);
  fclose(file);
  return out;
}

std::string withStations(const std::string& theirs) {
  time_t at = modified(kPlaces);
  std::string ours = read(kPlaces);
  placesLoaded = at;
  size_t key = theirs.find("\"destination_chargers\""), open = key == std::string::npos ? key : theirs.find('[', key);
  size_t first = ours.find('['), last = ours.rfind(']');
  if (open == std::string::npos || first == std::string::npos || last == std::string::npos || last <= first + 1) return theirs;
  size_t next = theirs.find_first_not_of(" \t\r\n", open + 1);
  std::string out;
  out.reserve(theirs.size() + ours.size());
  out.append(theirs, 0, open + 1).append(ours, first + 1, last - first - 1);
  if (next != std::string::npos && theirs[next] != ']') out += ',';
  return out.append(theirs, open + 1, std::string::npos);
}

void refresh(void* model) {
  time_t places = modified(kPlaces), live = modified(kLive);
  if (places != placesLoaded) {
    placesLoaded = places;
    qt<void (*)(void*)>("_ZN21CachedKnownPlacesList4loadEv")(qt<void* (*)()>("_ZN23DestinationChargersList8instanceEv")());
  }
  if (live && live != liveLoaded && time(nullptr) - live < kStaleSeconds) {
    liveLoaded = live;
    qt<void (*)(void*, const Bytes&)>("_ZN21ChargerUsabilityModel13parseResponseERK10QByteArray")(model, Bytes(read(kLive)));
  }
}

void loadSites() {
  struct stat info;
  std::string path = kData + "charge_pins.txt";
  if (stat(path.c_str(), &info) || info.st_mtime == loaded) return;
  FILE* file = fopen(path.c_str(), "r");
  if (!file) return;
  sites.clear();
  double lat, lng;
  char key[64];
  while (fscanf(file, "%lf %lf %63s", &lat, &lng, key) == 3) sites[{lround(lat * 1e5), lround(lng * 1e5)}] = key;
  fclose(file);
  loaded = info.st_mtime;
}

Image* imageFor(const std::string& key) {
  auto found = images.find(key);
  if (found != images.end()) return found->second;
  static auto construct = qt<void (*)(void*, const char*, const char*)>("_ZN6QImageC1EPKcS1_");
  static auto isNull = qt<bool (*)(const void*)>("_ZNK6QImage6isNullEv");
  static auto convert = qt<Image (*)(const void*, const int&)>("_ZN7QPixmap9fromImageERK6QImage6QFlagsIN2Qt19ImageConversionFlagEE");
  Image* pixmap = nullptr;
  if (construct && isNull && convert) {
    Image* image = new Image();
    construct(image, (kData + "charge_logos/" + key + ".png").c_str(), nullptr);
    if (!isNull(image)) pixmap = new Image(convert(image, 0));
  }
  return images[key] = pixmap;
}

Image* find(double lat, double lng) {
  long y = lround(lat * 1e5), x = lround(lng * 1e5);
  for (long dy : {0, -1, 1})
    for (long dx : {0, -1, 1}) {
      auto site = sites.find({y + dy, x + dx});
      if (site != sites.end()) return imageFor(site->second);
    }
  return nullptr;
}

void paint(const void* marker, void* painter, uint64_t size) {
  std::lock_guard<std::mutex> lock(mutex);
  auto found = markers.find(marker);
  if (found == markers.end() || !found->second) return;
  static auto microdot = qt<bool (*)(const void*)>("_ZNK36DestinationChargerAvailabilityMarker10isMicrodotEv");
  static auto draw = qt<void (*)(void*, const Rect&, const void*, const Rect&)>("_ZN8QPainter10drawPixmapERK6QRectFRK7QPixmapS2_");
  static auto width = qt<int (*)(const void*)>("_ZNK7QPixmap5widthEv");
  static auto hint = qt<void (*)(void*, int, bool)>("_ZN8QPainter13setRenderHintENS_10RenderHintEb");
  if (!draw || !width || !hint || !microdot || microdot(marker)) return;
  double w = int32_t(size), h = int32_t(size >> 32);
  if (w < 20 || h < 20) return;
  bool pill = w > h * 1.1;
  double side = std::min(h * 0.58, w * (pill ? 0.4 : 0.7)), center = w * (pill ? 0.295 : 0.5), source = width(found->second);
  hint(painter, 4, true);
  draw(painter, Rect{center - side / 2, h * 0.435 - side / 2, side, side}, found->second, Rect{0, 0, source, source});
}


void markerUpdated(void* marker, const void* place) {
  static auto original = qt<void (*)(void*, const void*)>("_ZN36DestinationChargerAvailabilityMarker18updateAvailabilityEPK5Place");
  original(marker, place);
  static auto locate = qt<Location (*)(const void*)>("_ZNK5Place11geoLocationEv");
  if (!place || !locate) return;
  Location location = locate(place);
  std::lock_guard<std::mutex> lock(mutex);
  loadSites();
  Image* image = find(location.lat, location.lng);
  if (markers.size() > 200000) markers.clear();
  markers[marker] = image;
}

void markerDrawn(void* marker, void* painter) {
  static auto original = qt<void (*)(void*, void*)>("_ZN36DestinationChargerAvailabilityMarker4drawER8QPainter");
  static auto size = qt<uint64_t (*)(const void*)>("_ZNK36DestinationChargerAvailabilityMarker11getIconSizeEv");
  original(marker, painter);
  if (size) paint(marker, painter, size(marker));
}

void markerDrawnSelected(void* marker, void* painter) {
  static auto original = qt<void (*)(void*, void*)>("_ZN36DestinationChargerAvailabilityMarker12drawSelectedER8QPainter");
  static auto size = qt<uint64_t (*)(const void*)>("_ZNK36DestinationChargerAvailabilityMarker19getSelectedIconSizeEv");
  original(marker, painter);
  if (size) paint(marker, painter, size(marker));
}

Places placesRead(void* list, const Bytes& data, const void* file, bool localized) {
  static auto original = qt<Places (*)(void*, const Bytes&, const void*, bool)>("_ZN21CachedKnownPlacesList11deserializeERK10QByteArrayRK7QStringb");
  static auto table = qt<void**>("_ZTV23DestinationChargersList");
  if (localized || !table || *static_cast<void***>(list) != table + 2) return original(list, data, file, localized);
  return original(list, Bytes(withStations({static_cast<const char*>(data.d->data), size_t(data.d->size)})), file, localized);
}

void statusRequested(void* model, Strings& ids) {
  static auto original = qt<void (*)(void*, Strings&)>("_ZN21ChargerUsabilityModel18updateStatusForIDsER11QStringList");
  std::string rest;
  bool ours = false;
  for (int i = ids.d->begin; i < ids.d->end; i++) {
    const Block* id = ids.d->array[i];
    auto text = static_cast<const uint16_t*>(id->data);
    std::string guid(text, text + id->size);
    if (!guid.compare(0, sizeof kGuid - 1, kGuid)) ours = true;
    else rest += (rest.empty() ? "" : ",") + guid;
  }
  if (!ours) return original(model, ids);
  if (rest.empty()) return;
  static auto split = qt<Strings (*)(const Text&, const Text&, int, int)>("_ZNK7QString5splitERKS_NS_13SplitBehaviorEN2Qt15CaseSensitivityE");
  Strings theirs = split(Text(rest), Text(","), 0, 1);
  original(model, theirs);
}

Location carLocation() {
  static auto manager = qt<void* (*)()>("_ZN15LocationManager8instanceEv");
  static auto current = qt<Location (*)(void*, bool)>("_ZN15LocationManager15currentLocationEb");
  return manager && current ? current(manager(), false) : Location{};
}

void noteCar() {
  if (access((kData + "charge_pins.txt").c_str(), F_OK)) return;
  Location car = carLocation();
  if (!std::isfinite(car.lat) || !std::isfinite(car.lng) || (std::fabs(car.lat) < 0.01 && std::fabs(car.lng) < 0.01)) return;
  std::string path = kData + "charge_car.json", fresh = kData + "charge_car_new.json";
  FILE* file = fopen(fresh.c_str(), "w");
  if (!file) return;
  bool ok = fprintf(file, "[%.6f, %.6f]\n", car.lat, car.lng) > 0;
  if (!fclose(file) && ok) rename(fresh.c_str(), path.c_str());
}

void dataRequested(void* model) {
  static auto original = qt<void (*)(void*)>("_ZN21ChargerUsabilityModel11requestDataEv");
  original(model);
  noteCar();
  refresh(model);
}

const char kCenter[] = "_ZN24LocationSearchController29setSearchCenterByTrackingModeEb";
const char kMapReleased[] = "_ZN10NativeMaps13NativeMapView11mapReleasedEi";
const char kDragged[] = "_ZN10NativeMaps13NativeMapView7draggedEi5QSize";
const char kChargerSearch[] = "_ZN24LocationSearchController13chargerSearchEv";
const char kFit[] = "_ZN16NavigationWindow28fitLocationsForChargerSearchER7QVectorI18LocationCoordinateES3_";
const char kVisualCenter[] = "_ZN10NativeMaps13NativeMapView15setVisualCenterERK6QPointb";
void* searcher;
int refreshes;
bool dragging, dragged, refreshing, quiet;
double dragLat, dragLng;
int64_t releasedAt, refreshedAt = -60000;

int64_t clockNow() {
  timespec t;
  clock_gettime(CLOCK_MONOTONIC, &t);
  return t.tv_sec * 1000 + t.tv_nsec / 1000000;
}

bool flag(const char* name) {
  auto value = static_cast<const bool*>(dlsym(RTLD_DEFAULT, name));
  return value && value[73];
}

Location mapCenter() {
  auto value = static_cast<const char*>(dlsym(RTLD_DEFAULT, "NAVGUI_mapCenter"));
  Location center{};
  if (value) memcpy(&center.lat, value + 104, 8), memcpy(&center.lng, value + 112, 8);
  return center;
}

double pixelsMoved(const Location& to) {
  auto zoom = static_cast<const char*>(dlsym(RTLD_DEFAULT, "NAVGUI_mapZoom"));
  double level = 0;
  if (zoom) memcpy(&level, zoom + 80, 8);
  if (!(level > 1 && level < 25)) return 0;
  double y = (dragLat - to.lat) * 111320, x = (dragLng - to.lng) * 111320 * std::cos(to.lat * M_PI / 180);
  return std::hypot(x, y) / (156543.03 * std::cos(to.lat * M_PI / 180) / std::exp2(level));
}

void centerChosen(void* controller, bool tracking) {
  static auto original = qt<void (*)(void*, bool)>(kCenter);
  searcher = controller;
  quiet = refreshing;
  original(controller, tracking);
}

void mapDragged(void* view, int finger, uint64_t by) {
  static auto original = qt<void (*)(void*, int, uint64_t)>(kDragged);
  if (!dragged) {
    Location at = mapCenter();
    dragLat = at.lat, dragLng = at.lng;
  }
  dragging = dragged = true;
  original(view, finger, by);
}

void mapReleased(void* view, int finger) {
  static auto original = qt<void (*)(void*, int)>(kMapReleased);
  original(view, finger);
  dragging = false;
  if (!dragged) return;
  if (!searcher || !flag("NAVGUI_chargerSearchActive")) {
    dragged = false;
    return;
  }
  releasedAt = clockNow();
  refreshes++;
  qt<void (*)(int, void*, const char*)>("_ZN6QTimer10singleShotEiP7QObjectPKc")(1600, searcher, "1chargerSearch()");
}

void chargersSearched(void* controller) {
  static auto original = qt<void (*)(void*)>(kChargerSearch);
  if (!refreshes) {
    quiet = false;
    return original(controller);
  }
  refreshes--;
  if (dragging || !dragged || clockNow() - releasedAt < 1500) return;
  dragged = false;
  if (!flag("NAVGUI_chargerSearchActive") || !qt<bool (*)(void*)>("_ZNK24LocationSearchController9isVisibleEv")(controller) || pixelsMoved(mapCenter()) < 120) return;
  refreshedAt = clockNow();
  refreshing = true;
  qt<void (*)(void*)>("_ZN24LocationSearchController10redoSearchEv")(controller);
  refreshing = false;
}

void resultsFitted(void* window, void* near, void* rest) {
  static auto original = qt<void (*)(void*, void*, void*)>(kFit);
  if (!quiet || clockNow() - refreshedAt > 8000) original(window, near, rest);
}

void visualCenterSet(void* view, const void* at, bool animate) {
  static auto original = qt<void (*)(void*, const void*, bool)>(kVisualCenter);
  if (!refreshing) original(view, at, animate);
}

struct Patch { const char* name; void* replacement; };
const Patch kPatches[] = {
    {"_ZN36DestinationChargerAvailabilityMarker18updateAvailabilityEPK5Place", reinterpret_cast<void*>(markerUpdated)},
    {"_ZN36DestinationChargerAvailabilityMarker4drawER8QPainter", reinterpret_cast<void*>(markerDrawn)},
    {"_ZN36DestinationChargerAvailabilityMarker12drawSelectedER8QPainter", reinterpret_cast<void*>(markerDrawnSelected)},
    {"_ZN21CachedKnownPlacesList11deserializeERK10QByteArrayRK7QStringb", reinterpret_cast<void*>(placesRead)},
    {"_ZN21ChargerUsabilityModel18updateStatusForIDsER11QStringList", reinterpret_cast<void*>(statusRequested)},
    {"_ZN21ChargerUsabilityModel11requestDataEv", reinterpret_cast<void*>(dataRequested)},
    {kCenter, reinterpret_cast<void*>(centerChosen)},
    {kDragged, reinterpret_cast<void*>(mapDragged)},
    {kMapReleased, reinterpret_cast<void*>(mapReleased)},
    {kChargerSearch, reinterpret_cast<void*>(chargersSearched)},
    {kFit, reinterpret_cast<void*>(resultsFitted)},
    {kVisualCenter, reinterpret_cast<void*>(visualCenterSet)},
};

int install(dl_phdr_info* info, size_t, void* count) {
  if (!strstr(info->dlpi_name, "libQtCarGUI.so")) return 0;
  uintptr_t base = info->dlpi_addr, relroStart = 0, relroEnd = 0;
  const ElfW(Dyn)* dynamic = nullptr;
  for (int i = 0; i < info->dlpi_phnum; i++) {
    const auto& segment = info->dlpi_phdr[i];
    if (segment.p_type == PT_DYNAMIC) dynamic = reinterpret_cast<const ElfW(Dyn)*>(base + segment.p_vaddr);
    if (segment.p_type == PT_GNU_RELRO) relroStart = base + segment.p_vaddr, relroEnd = relroStart + segment.p_memsz;
  }
  if (!dynamic) return 1;
  std::map<ElfW(Sxword), uintptr_t> table;
  for (; dynamic->d_tag != DT_NULL; dynamic++) table[dynamic->d_tag] = dynamic->d_un.d_ptr;
  auto address = [&](ElfW(Sxword) tag) { return table[tag] < base ? table[tag] + base : table[tag]; };
  auto symbols = reinterpret_cast<const ElfW(Sym)*>(address(DT_SYMTAB));
  auto strings = reinterpret_cast<const char*>(address(DT_STRTAB));
  const uintptr_t page = sysconf(_SC_PAGESIZE);
  for (auto part : {std::make_pair(DT_JMPREL, DT_PLTRELSZ), std::make_pair(DT_RELA, DT_RELASZ)}) {
    auto entries = reinterpret_cast<const ElfW(Rela)*>(address(part.first));
    for (size_t i = 0; i < table[part.second] / sizeof *entries; i++) {
      auto index = ELF64_R_SYM(entries[i].r_info);
      if (!index) continue;
      const char* name = strings + symbols[index].st_name;
      if (strncmp(name, "_Z", 2)) continue;
      for (const auto& patch : kPatches) {
        if (strcmp(name, patch.name)) continue;
        auto slot = reinterpret_cast<void**>(base + entries[i].r_offset);
        if (part.first == DT_RELA && *slot != dlsym(RTLD_DEFAULT, name)) continue;
        uintptr_t at = reinterpret_cast<uintptr_t>(slot), start = at & ~(page - 1);
        bool sealed = at >= relroStart && at < relroEnd;
        if (sealed && mprotect(reinterpret_cast<void*>(start), page, PROT_READ | PROT_WRITE)) continue;
        __atomic_store_n(slot, patch.replacement, __ATOMIC_SEQ_CST);
        if (sealed) mprotect(reinterpret_cast<void*>(start), page, PROT_READ);
        ++*static_cast<int*>(count);
      }
    }
  }
  return 1;
}

const char* const kNeeded[] = {
    "_ZN10QByteArrayC1EPKci", "_Z5qFreePv", "_ZN7QString8fromUtf8EPKci", "_ZN7QString4freeEPNS_4DataE", "_ZN5QListI7QStringED1Ev",
    "_ZNK7QString5splitERKS_NS_13SplitBehaviorEN2Qt15CaseSensitivityE", "_ZTV23DestinationChargersList", "_ZN23DestinationChargersList8instanceEv",
    "_ZN21CachedKnownPlacesList4loadEv", "_ZN6QTimer10singleShotEiP7QObjectPKc", "_ZN21ChargerUsabilityModel8instanceEv",
    "_ZN21ChargerUsabilityModel13parseResponseERK10QByteArray", "_ZN24LocationSearchController10redoSearchEv",
    "_ZNK24LocationSearchController9isVisibleEv", "NAVGUI_chargerSearchActive", "NAVGUI_mapCenter", "NAVGUI_mapZoom",
};

bool compatible() {
  const char* missing = nullptr;
  for (auto name : kNeeded)
    if (!dlsym(RTLD_DEFAULT, name)) missing = name;
  for (const auto& patch : kPatches)
    if (!dlsym(RTLD_DEFAULT, patch.name)) missing = patch.name;
  fprintf(stderr, "charge-hook: %s%s\n", missing ? "disabled, missing " : "active", missing ? missing : "");
  return !missing;
}

bool start() {
  if (!dlsym(RTLD_DEFAULT, "_ZN21ChargerUsabilityModel11requestDataEv") || !compatible()) return false;
  int count = 0;
  dl_iterate_phdr(install, &count);
  auto app = qt<void**>("_ZN16QCoreApplication4selfE");
  bool running = app && *app;
  fprintf(stderr, "charge-hook: %d places connected, %s\n", count, running ? "interface running" : "interface starting");
  if (running)
    qt<void (*)(int, void*, const char*)>("_ZN6QTimer10singleShotEiP7QObjectPKc")(500, qt<void* (*)()>("_ZN21ChargerUsabilityModel8instanceEv")(), "1requestData()");
  return true;
}

const bool started = start();

}  // namespace
