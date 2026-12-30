#define _GNU_SOURCE
#include <ctype.h>
#include <dirent.h>
#include <elf.h>
#include <errno.h>
#include <fcntl.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/ptrace.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <sys/user.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

static void pause_ms(long ms) {
  struct timespec t = {ms / 1000, ms % 1000 * 1000000};
  nanosleep(&t, NULL);
}

static unsigned long symbol(const char *path, const char *name) {
  unsigned long found = 0;
  int fd = open(path, O_RDONLY | O_CLOEXEC);
  struct stat info;
  if (fd < 0) return 0;
  if (!fstat(fd, &info)) {
    char *file = mmap(NULL, info.st_size, PROT_READ, MAP_PRIVATE, fd, 0);
    if (file != MAP_FAILED) {
      Elf64_Ehdr *head = (Elf64_Ehdr *)file;
      Elf64_Shdr *parts = (Elf64_Shdr *)(file + head->e_shoff);
      for (int i = 0; i < head->e_shnum && !found; i++) {
        if (parts[i].sh_type != SHT_DYNSYM) continue;
        Elf64_Sym *symbols = (Elf64_Sym *)(file + parts[i].sh_offset);
        const char *strings = file + parts[parts[i].sh_link].sh_offset;
        for (size_t k = 0; k < parts[i].sh_size / sizeof *symbols; k++)
          if (symbols[k].st_value && !strcmp(strings + symbols[k].st_name, name)) {
            found = symbols[k].st_value;
            break;
          }
      }
      munmap(file, info.st_size);
    }
  }
  close(fd);
  return found;
}

static int inspect(pid_t pid, const char *library, unsigned long *entry) {
  char path[64], line[1024], file[600], full[700];
  int loaded = 0;
  snprintf(path, sizeof path, "/proc/%d/maps", pid);
  FILE *maps = fopen(path, "r");
  if (!maps) return -1;
  while (fgets(line, sizeof line, maps)) {
    unsigned long base, offset;
    if (sscanf(line, "%lx-%*x %*s %lx %*s %*s %599s", &base, &offset, file) != 3) continue;
    if (strstr(file, strrchr(library, '/'))) loaded = 1;
    const char *name = strrchr(file, '/');
    if (*entry || offset || !name || (strncmp(name, "/libc.so", 8) && strncmp(name, "/libc-2", 7) && strncmp(name, "/libdl", 6))) continue;
    snprintf(full, sizeof full, "/proc/%d/root%s", pid, file);
    unsigned long at = symbol(full, "dlopen");
    if (!at) continue;
    entry[0] = base + at;
    at = symbol(full, "dlerror");
    entry[1] = at ? base + at : 0;
  }
  fclose(maps);
  return loaded;
}

static int waiting(long call) {
  return call == 7 || call == 23 || call == 232 || call == 270 || call == 271 || call == 281;
}

static int stopped(pid_t pid, int *status, int ms) {
  for (; ms > 0; ms -= 2) {
    pid_t got = waitpid(pid, status, __WALL | WNOHANG);
    if (got == pid) return WIFSTOPPED(*status);
    if (got < 0) return 0;
    pause_ms(2);
  }
  return 0;
}

static int attach(pid_t pid, struct user_regs_struct *regs) {
  int status;
  long seen = -1;
  for (int i = 0; i < 200; i++) {
    if (ptrace(PTRACE_SEIZE, pid, 0, 0)) return -1;
    if (ptrace(PTRACE_INTERRUPT, pid, 0, 0) || !stopped(pid, &status, 2000)) return -1;
    if (status >> 16 == PTRACE_EVENT_STOP && !ptrace(PTRACE_GETREGS, pid, 0, regs)) {
      seen = regs->orig_rax;
      if (waiting(seen) || (i >= 40 && seen == SYS_ioctl)) return 0;
    }
    int sig = status >> 16 ? 0 : WSTOPSIG(status);
    ptrace(PTRACE_DETACH, pid, 0, sig);
    pause_ms(25);
  }
  printf("charge-inject: pid=%d busy, last call %ld\n", pid, seen);
  errno = EBUSY;
  return -1;
}

static int put(pid_t pid, unsigned long to, const char *data, size_t length) {
  for (size_t i = 0; i < length; i += 8) {
    long word = 0;
    memcpy(&word, data + i, length - i < 8 ? length - i : 8);
    if (ptrace(PTRACE_POKEDATA, pid, to + i, word)) return -1;
  }
  return 0;
}

static int invoke(pid_t pid, struct user_regs_struct call, unsigned long entry, unsigned long *answer) {
  int status, sig = 0;
  call.rax = 0;
  call.orig_rax = -1;
  call.rip = entry;
  if (ptrace(PTRACE_POKEDATA, pid, call.rsp, 0) || ptrace(PTRACE_SETREGS, pid, 0, &call)) return -1;
  while (!ptrace(PTRACE_CONT, pid, 0, sig)) {
    if (!stopped(pid, &status, 15000)) {
      ptrace(PTRACE_INTERRUPT, pid, 0, 0);
      stopped(pid, &status, 2000);
      errno = ETIMEDOUT;
      return -1;
    }
    struct user_regs_struct now;
    ptrace(PTRACE_GETREGS, pid, 0, &now);
    sig = status >> 16 ? 0 : WSTOPSIG(status);
    if (sig != SIGSEGV) continue;
    *answer = now.rax;
    errno = EFAULT;
    return now.rip ? -1 : 0;
  }
  return -1;
}

static void explain(pid_t pid, struct user_regs_struct call, unsigned long entry) {
  unsigned long at = 0;
  char text[400] = "";
  if (!entry || invoke(pid, call, entry, &at) || !at) return;
  for (size_t i = 0; i + 8 < sizeof text && !memchr(text, 0, i); i += 8) {
    errno = 0;
    long word = ptrace(PTRACE_PEEKDATA, pid, at + i, 0);
    if (errno) break;
    memcpy(text + i, &word, 8);
  }
  printf("charge-inject: %s\n", text);
}

static int load(pid_t pid, const char *library, const unsigned long *entry) {
  struct user_regs_struct before, call;
  if (attach(pid, &before)) return -1;
  size_t length = strlen(library) + 1;
  unsigned long text = (before.rsp - 1024 - length) & ~15UL, handle = 0;
  call = before;
  call.rdi = text;
  call.rsi = 2;
  call.rsp = text - 8;
  if (before.orig_rax != SYS_ioctl || (long)before.rax == -516) {
    before.rax = -EINTR;
    before.orig_rax = -1;
  }
  int result = put(pid, text, library, length) || invoke(pid, call, entry[0], &handle) ? -1 : 0, reason = errno;
  if (!result && !handle) {
    explain(pid, call, entry[1]);
    result = -1;
    reason = ELIBACC;
  }
  ptrace(PTRACE_SETREGS, pid, 0, &before);
  ptrace(PTRACE_DETACH, pid, 0, 0);
  errno = result ? reason : 0;
  return result;
}

static pid_t find(const char *name) {
  DIR *dir = opendir("/proc");
  struct dirent *item;
  pid_t pid = 0;
  char path[300], text[64];
  while (dir && !pid && (item = readdir(dir))) {
    if (!isdigit((unsigned char)item->d_name[0])) continue;
    snprintf(path, sizeof path, "/proc/%s/comm", item->d_name);
    FILE *file = fopen(path, "r");
    if (!file) continue;
    if (fgets(text, sizeof text, file)) {
      text[strcspn(text, "\n")] = 0;
      if (!strcmp(text, name)) pid = atoi(item->d_name);
    }
    fclose(file);
  }
  if (dir) closedir(dir);
  return pid;
}

static long now(void) {
  struct timespec t;
  clock_gettime(CLOCK_BOOTTIME, &t);
  return t.tv_sec;
}

int main(int argc, char **argv) {
  if (argc != 4 || !strchr(argv[2], '/')) return 2;
  setvbuf(stdout, NULL, _IOLBF, 0);
  int settle = atoi(argv[3]), tries = 0, crashes = 0;
  long loaded = 0, resume = 0;
  pid_t last = 0;
  for (;; pause_ms(2000)) {
    pid_t pid = find(argv[1]);
    if (pid != last && loaded) {
      crashes = now() - loaded < 120 ? crashes + 1 : 0;
      loaded = 0;
      if (crashes) printf("charge-inject: pid=%d ended early, %d in a row\n", last, crashes);
      if (crashes >= 4) {
        printf("charge-inject: paused for 6 hours\n");
        resume = now() + 6 * 3600;
        crashes = 0;
      }
    }
    if (loaded && now() - loaded >= 120) crashes = 0;
    if (pid != last) {
      last = pid;
      tries = 0;
      for (int i = 0; pid && i < settle && find(argv[1]) == pid; i++) pause_ms(1000);
      continue;
    }
    if (!pid || tries >= 3 || now() < resume) continue;
    unsigned long entry[2] = {0, 0};
    int state = inspect(pid, argv[2], entry);
    if (state) {
      tries = 3;
      printf("charge-inject: pid=%d %s\n", pid, state > 0 ? "already loaded" : "maps not readable");
      continue;
    }
    tries++;
    loaded = now();
    errno = 0;
    int result = entry[0] ? load(pid, argv[2], entry) : -1, reason = errno;
    if (result && find(argv[1]) == pid) loaded = 0;
    printf("charge-inject: pid=%d try=%d %s entry=%d errno=%d\n", pid, tries, result ? "failed" : "loaded", entry[0] != 0, reason);
  }
}
