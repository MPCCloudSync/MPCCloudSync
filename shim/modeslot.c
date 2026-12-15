// modeslot: LD_PRELOAD shim for MPC OS (Gen2 aarch64; Gen1 MPC and Force, 32-bit ARM) that turns unused ModeIDs (the
// free ones of 0x2090, 0x2092, 0x2099) into modes you can enter, leave and see, each a MENU tile whose page an outside
// app draws (mpc-vst-plugins docs/MPC_MODES.md; plugin-manager modeslot/).
//
// Several tiles: up to OMM_MAX_SLOTS apps share one shim. The Plugin Manager's own slot is made when its files are
// next to this library or in /data/mpc-addins/pm-app (as before); any other app asks for one with a file
// /data/mpc-addins/modeslot.d/<id>.slot (OMM_SLOTS_DIR), key=value lines: name, page_dir, icon, page, start. Every addin
// that wants a tile may ship its own copy of this library: the first copy MPC loads makes every slot and starts every
// app (OMM_MULTISLOT names it in the environment); later copies do nothing.
//
// Hooks (each one's entry checked against the profile before anything is changed):
//  1. getModeName(ModeID) -> juce::String (x8): the slot gets a name, so MPC can address it.
//  2. registerMode(manager, ModeID, Mode *): Main Mode's controller object is registered for the slot
//     too. Without a controller nothing handles the slot's buttons and it cannot be left
//     (device, 2026-11-22). MPC already shares that object between eight IDs.
//  3. The touch UI's mode-change handler (this, ModeID): records the current screen mode.
//  4. juce::ImageCache::getFromMemory(data, size) -> Image (x8): while the slot is the current mode,
//     MPC's "page coming soon" picture is swapped for our own PNG file, which the placeholder page
//     then draws the way it draws its own.
//  5. The MENU grid's icon lookup (ModeID) -> Image (x8): the slot gets our icon PNG. With the slot
//     named in MPC.settings (ModeMenuPage<p>Slot<s> = "Plugin Manager") it becomes a MENU tile.
//  6. ModeMenuOrder setup (order, const std::vector<ModeID> &, settings): the MENU grid is built from
//     that list of allowed modes, and saved names of other modes are dropped (MENU tile missing,
//     device 2026-11-22). The hook passes a copy with the slot appended.
//
// Stands aside when the slot turns out to be taken: if MPC's own getModeName has a name for it, or
// anything but the shim registers a controller for it, omm_yield is set and every hook passes
// through from then on (no name, controller, page, icon or tile of ours; one log line).
//
// Fails closed. Hooks are installed only when all of these hold:
//   - the process executable is called "MPC" and OMM_DISABLE is not set;
//   - the executable's GNU build-id is in the profile table below;
//   - every hooked function starts with exactly the expected four instructions, the String
//     constructor's first instruction matches, and every address lies in an executable segment.
// Otherwise it logs one line to stderr (MPC's journal) and changes nothing.
//
// Mechanism: per hook, the four entry instructions go to a trampoline (an adrp among them is
// rewritten as a load of its absolute value; other PC-relative instructions are refused), followed
// by a jump back to entry+16; the entry becomes "ldr x16, #8; br x16; .quad hook". This runs in a
// library constructor, before MPC starts any thread. The MPC binary has no BTI property note.

#define _GNU_SOURCE
#include <dirent.h>
#include <dlfcn.h>
#include <fcntl.h>
#include <link.h>
#include <sys/wait.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>

#include "modeslot.h"

// page.png, icon.png and an app's start script sit next to this library (/data/mpc-addins/<id>/).
#define APP_START "pm-app-start.sh"
#define OWN_TILE "tile.slot"
#define SLOTS_DIR "/data/mpc-addins/modeslot.d"
#define PM_APP_DIR "/data/mpc-addins/pm-app"

// The folder this library was loaded from ("" if unknown).
static void so_dir(char *out, size_t n)
{
    Dl_info di;
    out[0] = 0;
    if (!dladdr((void *)so_dir, &di) || !di.dli_fname || di.dli_fname[0] != '/') return;
    snprintf(out, n, "%s", di.dli_fname);
    char *sl = strrchr(out, '/');
    if (sl && sl != out) *sl = 0;
    else out[0] = 0;
}

// Start an app's script: fully detached (a double fork, so MPC never waits on it), and without LD_PRELOAD, so nothing
// it runs loads the addins. Called once per app, from MPC's start, after the slots are installed (or refused: an app
// still serves its web page without a tile).
static void start_script(const char *script)
{
    if (getenv("OMM_NO_APP") || !script[0]) return;
    if (access(script, R_OK) != 0) return;
    pid_t pid = fork();
    if (pid < 0) return;
    if (pid == 0) {
        if (fork() == 0) {
            setsid();
            unsetenv("LD_PRELOAD");
            unsetenv("OMM_MULTISLOT");
            int fd = open("/dev/null", O_RDWR);
            if (fd >= 0) { dup2(fd, 0); if (fd > 2) close(fd); }
            execl("/bin/sh", "sh", script, (char *)NULL);
            _exit(127);
        }
        _exit(0);
    }
    (void)waitpid(pid, NULL, 0);
    fprintf(stderr, "modeslot: started %s\n", script);
}
#define MAX_PAGE_PNG (16u << 20)

// Read by hook.S.
uintptr_t omm_tramp_addr, omm_reg_tramp_addr, omm_img_tramp_addr, omm_icon_tramp_addr, omm_order_tramp_addr;
uintptr_t omm_ctor;
uint32_t omm_alias_from;
uint32_t omm_cur_mode;          // last screen mode seen by hook 3
const void *omm_dummy_data;     // MPC's placeholder PNG
uint32_t omm_dummy_size;
const void *omm_png_data;       // the still page of the slot shown (kept current by the page host)
uint32_t omm_png_size;          // 0 = no picture: the placeholder stays
uint32_t omm_yield;             // 1 = a slot is someone else's: every hook passes through

struct omm_slot omm_slots[OMM_MAX_SLOTS];
uint32_t omm_nslots;
uint32_t omm_slot_ids[OMM_MAX_SLOTS + 1];   // 0-terminated (read by hook.S)
const char *omm_slot_names[OMM_MAX_SLOTS];
const void *omm_icon_datas[OMM_MAX_SLOTS];
uint32_t omm_icon_sizes[OMM_MAX_SLOTS];      // 0 = no icon (MPC's default: none)

static struct omm_slot_def defs[OMM_MAX_SLOTS];
static int ndefs = -1;          // -1: one slot from the profile (the tests' default)

void omm_set_slots(const struct omm_slot_def *d, int n)
{
    if (n > OMM_MAX_SLOTS) n = OMM_MAX_SLOTS;
    if (n < 0) n = 0;
    memcpy(defs, d, sizeof *d * (size_t)n);
    ndefs = n;
}

int omm_slot_index(uint32_t id)
{
    for (int i = 0; omm_slot_ids[i]; i++)
        if (omm_slot_ids[i] == id) return i;
    return -1;
}
uint32_t omm_img_refcount;      // offset of the reference count in an Image's pixel data (the 32-bit image hook)

#if defined(__aarch64__)
#include "profiles_a64.h"
#elif defined(__arm__)
#include "profiles_a32.h"
#else
#error "modeslot: no profiles for this architecture"
#endif

static void say(const char *fmt, const char *a, const char *b)
{
    fprintf(stderr, "modeslot: ");
    fprintf(stderr, fmt, a, b);
    fputc('\n', stderr);
}

struct main_info {
    int found;
    uintptr_t base;
    const ElfW(Phdr) *phdr;
    int phnum;
};

static int first_object(struct dl_phdr_info *info, size_t size, void *data)
{
    (void)size;
    struct main_info *m = data;
    m->found = 1;
    m->base = info->dlpi_addr;
    m->phdr = info->dlpi_phdr;
    m->phnum = info->dlpi_phnum;
    return 1; // the first object is the main program
}

int omm_main_build_id(uintptr_t *base, uint8_t *id, size_t cap, size_t *len)
{
    struct main_info m = {0};
    dl_iterate_phdr(first_object, &m);
    if (!m.found) return -1;
    *base = m.base;
    for (int i = 0; i < m.phnum; i++) {
        if (m.phdr[i].p_type != PT_NOTE) continue;
        const uint8_t *p = (const uint8_t *)(m.base + m.phdr[i].p_vaddr);
        const uint8_t *end = p + m.phdr[i].p_memsz;
        while (p + 12 <= end) {
            const ElfW(Nhdr) *n = (const ElfW(Nhdr) *)p;
            const uint8_t *name = p + 12;
            const uint8_t *desc = name + ((n->n_namesz + 3u) & ~3u);
            const uint8_t *next = desc + ((n->n_descsz + 3u) & ~3u);
            if (next > end) break;
            if (n->n_type == NT_GNU_BUILD_ID && n->n_namesz == 4 && !memcmp(name, "GNU", 4)) {
                if (n->n_descsz > cap) return -1;
                memcpy(id, desc, n->n_descsz);
                *len = n->n_descsz;
                return 0;
            }
            p = next;
        }
    }
    return -1;
}

static int in_segment(uintptr_t base, uintptr_t addr, size_t len, int exec)
{
    struct main_info m = {0};
    dl_iterate_phdr(first_object, &m);
    if (!m.found || m.base != base) return 0;
    for (int i = 0; i < m.phnum; i++) {
        const ElfW(Phdr) *ph = &m.phdr[i];
        if (ph->p_type != PT_LOAD || (exec && !(ph->p_flags & PF_X))) continue;
        uintptr_t lo = base + ph->p_vaddr, hi = lo + ph->p_memsz;
        if (addr >= lo && addr + len <= hi) return 1;
    }
    return 0;
}

static const char *check_site(uintptr_t base, const struct omm_site *s, int check_segments)
{
    const uint32_t *entry = (const uint32_t *)(base + s->addr);
    if (check_segments && !in_segment(base, (uintptr_t)entry, 4 * OMM_ENTRY_WORDS, 1)) return "hook address outside the executable segment";
    if (((uintptr_t)entry & 3) != 0) return "hook address not aligned";
    if (memcmp(entry, s->prologue, 4 * OMM_ENTRY_WORDS) != 0) return "entry instructions differ";
    return omm_arch_check_entry(s->prologue);
}

int omm_pick_slots(uintptr_t base, const struct omm_profile *p, uint32_t *out, int max)
{
    int n = 0;
    for (int i = 0; i < 4 && p->candidates[i] && n < max; i++) {
        uint32_t id = p->candidates[i];
        if (omm_arch_table_default(base, p->name_table, p->name_table_base, p->name_default, p->table_len, id) &&
            omm_arch_table_default(base, p->page_table, p->page_table_base, p->page_default, p->table_len, id))
            out[n++] = id;
    }
    return n;
}

uint32_t omm_pick_slot(uintptr_t base, const struct omm_profile *p)
{
    uint32_t id = 0;
    return omm_pick_slots(base, p, &id, 1) ? id : 0;
}

const char *omm_install(uintptr_t base, const struct omm_profile *p, int check_segments)
{
    enum { N = 7 };
    const struct omm_site *sites[N] = {&p->get_mode_name, &p->register_mode, &p->mode_changed,
                                       &p->image_from_memory, &p->mode_icon, &p->menu_order, &p->page_paint};
    void (*hooks[N])(void) = {(void (*)(void))omm_hook, (void (*)(void))omm_reg_hook, (void (*)(void))omm_mode_hook_c,
                              (void (*)(void))omm_img_hook, (void (*)(void))omm_icon_hook,
                              (void (*)(void))omm_order_hook, (void (*)(void))omm_paint_hook};
    uintptr_t *tramps[N] = {&omm_tramp_addr, &omm_reg_tramp_addr, &omm_mode_tramp_addr, &omm_img_tramp_addr,
                            &omm_icon_tramp_addr, &omm_order_tramp_addr, &omm_paint_tramp_addr};
    const uint32_t *ctor = (const uint32_t *)(base + p->string_ctor);
    const char *err;

    // Every check first, so a refusal changes nothing. Hook 1 is required; 2..6 are optional.
    if (!p->get_mode_name.addr) return "no getModeName in the profile";
    if (p->mode_icon.addr && !p->image_from_memory.addr) return "icon hook needs the image hook";
    for (int i = 0; i < N; i++)
        if (sites[i]->addr && (err = check_site(base, sites[i], check_segments))) return err;
    if (check_segments && !in_segment(base, (uintptr_t)ctor, 4, 1)) return "hook address outside the executable segment";
    if (*ctor != p->string_ctor_first) return "String constructor differs";
    if (check_segments && (!in_segment(base, base + p->name_table, 2 * p->table_len, 0) ||
                           !in_segment(base, base + p->page_table, 2 * p->table_len, 0)))
        return "mode tables outside the program";
    // 7. the live page host: every MPC function it calls, and the mouse slots it replaces
    if (p->page_paint.addr) {
        if (!p->mode_changed.addr || !p->image_from_memory.addr) return "page host needs the mode and image hooks";
        const struct omm_fn *f[6] = {&p->repaint, &p->repaint_area, &p->memstream_ctor, &p->memstream_dtor, &p->find_format,
                                     p->set_bounds.addr ? &p->set_bounds : &p->repaint};
        for (int i = 0; i < 6; i++) {
            if (check_segments && !in_segment(base, base + f[i]->addr, 4, 1)) return "page host function outside the program";
            if (*(const uint32_t *)(base + f[i]->addr) != f[i]->first) return "page host function differs";
        }
        for (int i = 0; i < 3; i++) {
            if (check_segments && !in_segment(base, base + p->mouse_slots[i], 8, 0)) return "mouse slot outside the program";
            if (*(const uintptr_t *)(base + p->mouse_slots[i]) != base + p->mouse_default) return "mouse slot differs";
        }
    }
    struct omm_slot_def one;
    const struct omm_slot_def *want = defs;
    int nwant = ndefs;
    if (nwant < 0) { // one slot from the profile
        memset(&one, 0, sizeof one);
        snprintf(one.name, sizeof one.name, "%s", p->slot_name);
        const char *d = getenv("OMM_PAGE_DIR");
        snprintf(one.page_dir, sizeof one.page_dir, "%s", d && *d && strlen(d) < 80 ? d : "/run/openmpc-page");
        want = &one;
        nwant = 1;
    }
    if (nwant == 0) return "no app asked for a tile";
    uint32_t ids[OMM_MAX_SLOTS] = {0};
    int got = omm_pick_slots(base, p, ids, nwant);
    if (!got) return "no free mode slot (all candidates are in use)";
    if ((p->image_from_memory.addr != 0) != (p->mode_changed.addr != 0)) return "image hook needs the mode hook";
    const void *dummy = NULL;
    if (p->image_from_memory.addr) {
        const void *const *var = (const void *const *)(base + p->placeholder_ptr_var);
        if (check_segments && !in_segment(base, (uintptr_t)var, 8, 0)) return "placeholder pointer outside the program";
        dummy = *var;
        if (check_segments && !in_segment(base, (uintptr_t)dummy, p->placeholder_size, 0))
            return "placeholder picture outside the program";
        if (memcmp(dummy, "\x89PNG", 4) != 0) return "placeholder is not a PNG";
    }

    long pg = sysconf(_SC_PAGESIZE);
    if (pg <= 0) return "no page size";
    uint32_t *t = mmap(NULL, (size_t)pg, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    if (t == MAP_FAILED) return "mmap failed";
    for (int i = 0; i < N; i++)
        if (sites[i]->addr) {
            uintptr_t a = base + sites[i]->addr;
            omm_fill_tramp(t + OMM_TRAMP_WORDS * i, (const uint32_t *)a, a);
            *tramps[i] = (uintptr_t)(t + OMM_TRAMP_WORDS * i);
        }
    if (mprotect(t, (size_t)pg, PROT_READ | PROT_EXEC) != 0) {
        munmap(t, (size_t)pg);
        return "mprotect trampoline failed";
    }
    __builtin___clear_cache((char *)t, (char *)(t + OMM_TRAMP_WORDS * N));

    omm_ctor = (uintptr_t)ctor;
    memset(omm_slots, 0, sizeof omm_slots);
    memset(omm_slot_ids, 0, sizeof omm_slot_ids);
    for (int i = 0; i < got; i++) {
        struct omm_slot *sl = &omm_slots[i];
        snprintf(sl->name, sizeof sl->name, "%.39s", want[i].name[0] ? want[i].name : p->slot_name);
        snprintf(sl->frame_path, sizeof sl->frame_path, "%s/frame.png", want[i].page_dir);
        snprintf(sl->sock_path, sizeof sl->sock_path, "%s/input.sock", want[i].page_dir);
        omm_slot_names[i] = sl->name;
        omm_icon_datas[i] = NULL;
        omm_icon_sizes[i] = 0;
    }
    omm_nslots = (uint32_t)got;
    omm_alias_from = p->alias_from;
    omm_dummy_data = dummy;
    omm_dummy_size = p->placeholder_size;
    omm_img_refcount = p->img_refcount;

    if (p->page_paint.addr) {
        struct omm_live_fns lf = {
            .repaint = (void (*)(void *))(base + p->repaint.addr),
            .repaint_area = omm_arch_repaint_rect(base + p->repaint_area.addr),
            .memstream_ctor = (void (*)(void *, const void *, size_t, int))(base + p->memstream_ctor.addr),
            .memstream_dtor = (void (*)(void *))(base + p->memstream_dtor.addr),
            .find_format = (void *(*)(void *))(base + p->find_format.addr),
            .decode_vslot = p->decode_vslot,
            .page_component_offset = p->page_component_offset,
            .set_bounds = p->set_bounds.addr && !(getenv("OMM_FULL_HEIGHT") && !strcmp(getenv("OMM_FULL_HEIGHT"), "0"))
                              ? (void (*)(void *, int, int, int, int))(base + p->set_bounds.addr) : NULL,
            .dummy_page_offset = p->dummy_page_offset,
            .page_holder_field = p->page_holder_field,
            .page_vtable = p->page_vtable ? base + p->page_vtable : 0,
            .wrapper_vtable = p->wrapper_vtable ? base + p->wrapper_vtable : 0,
            .comp_parent = p->comp_parent, .comp_bounds = p->comp_bounds,
            .comp_children = p->comp_children, .comp_children_used = p->comp_children_used, .img_refcount = p->img_refcount,
            .whole_screen = !(getenv("OMM_FULL_HEIGHT") && !strcmp(getenv("OMM_FULL_HEIGHT"), "1")),
        };
        omm_live_setup(&lf);
        // The mouse slots live in RELRO: writable just for the write.
        uintptr_t lo = (base + p->mouse_slots[0]) & ~((uintptr_t)pg - 1);
        uintptr_t hi = (base + p->mouse_slots[2] + 8 + (uintptr_t)pg - 1) & ~((uintptr_t)pg - 1);
        if (mprotect((void *)lo, hi - lo, PROT_READ | PROT_WRITE) != 0) return "mprotect vtable (write) failed";
        void (*m[3])(void *, const float *) = {omm_mouse_down, omm_mouse_drag, omm_mouse_up};
        for (int i = 0; i < 3; i++) *(uintptr_t *)(base + p->mouse_slots[i]) = (uintptr_t)m[i];
        if (mprotect((void *)lo, hi - lo, PROT_READ) != 0) return "mprotect vtable (read) failed";
    }

    for (int i = 0; i < got; i++) omm_slot_ids[i] = ids[i];
    // The name hook last: until it is in, nothing can ask for the slots.
    for (int i = N - 1; i >= 0; i--)
        if (sites[i]->addr && (err = omm_arch_patch((uint32_t *)(base + sites[i]->addr), hooks[i], pg))) return err;
    return NULL;
}

void omm_order_hook(void *order, const struct omm_mode_vec *modes, void *settings)
{
    void (*orig)(void *, const struct omm_mode_vec *, void *) =
        (void (*)(void *, const struct omm_mode_vec *, void *))omm_order_tramp_addr;
    size_t n = (size_t)(modes->end - modes->begin);
    static int said;
    if (omm_yield) {
        if (!said++) fprintf(stderr, "modeslot: a slot (%#x...) is used by something else; standing aside\n", (unsigned)omm_slot_ids[0]);
        orig(order, modes, settings);
        return;
    }
    // MPC copies the list (ModeMenuOrderImpl), so a temporary is enough. A slot already in MPC's list is not ours to add.
    uint32_t *buf = malloc((n + OMM_MAX_SLOTS) * sizeof *buf);
    if (!buf) {
        orig(order, modes, settings);
        return;
    }
    if (n) memcpy(buf, modes->begin, n * sizeof *buf);
    size_t m = n;
    for (int k = 0; omm_slot_ids[k]; k++) {
        int have = 0;
        for (size_t i = 0; i < n; i++) have |= modes->begin[i] == omm_slot_ids[k];
        if (!have) buf[m++] = omm_slot_ids[k];
    }
    if (m == n) {
        free(buf);
        orig(order, modes, settings);
        return;
    }
    struct omm_mode_vec v = {buf, buf + m, buf + m};
    orig(order, &v, settings);
    free(buf);
}

static size_t load_png(const char *path, const void **data, uint32_t *size)
{
    int fd = open(path, O_RDONLY | O_CLOEXEC);
    if (fd < 0) return 0;
    struct stat st;
    void *buf = NULL;
    size_t n = 0;
    if (fstat(fd, &st) == 0 && st.st_size > 8 && (size_t)st.st_size <= MAX_PAGE_PNG &&
        (buf = malloc((size_t)st.st_size)) != NULL) {
        while (n < (size_t)st.st_size) {
            ssize_t r = read(fd, (char *)buf + n, (size_t)st.st_size - n);
            if (r <= 0) break;
            n += (size_t)r;
        }
    }
    close(fd);
    if (!buf || n != (size_t)st.st_size || memcmp(buf, "\x89PNG\r\n\x1a\n", 8) != 0) {
        free(buf);
        return 0;
    }
    *data = buf; // kept for the life of the process: ImageCache keys on this pointer
    *size = (uint32_t)n;
    return n;
}

size_t omm_load_slot_page(int i, const char *path)
{
    if (i < 0 || i >= OMM_MAX_SLOTS) return 0;
    size_t n = load_png(path, &omm_slots[i].png_data, &omm_slots[i].png_size);
    if (n && omm_cur_slot == i) {
        omm_png_data = omm_slots[i].png_data;
        omm_png_size = omm_slots[i].png_size;
    }
    return n;
}

size_t omm_load_slot_icon(int i, const char *path)
{
    if (i < 0 || i >= OMM_MAX_SLOTS) return 0;
    return load_png(path, &omm_icon_datas[i], &omm_icon_sizes[i]);
}

size_t omm_load_page(const char *path) { return omm_load_slot_page(0, path); }
size_t omm_load_icon(const char *path) { return omm_load_slot_icon(0, path); }

static void trim(char *s)
{
    size_t n = strlen(s);
    while (n && (s[n - 1] == '\n' || s[n - 1] == '\r' || s[n - 1] == ' ' || s[n - 1] == '\t')) s[--n] = 0;
}

static int by_name(const void *a, const void *b) { return strcmp(*(char *const *)a, *(char *const *)b); }

static int parse_slot(const char *path, struct omm_slot_def *def);

// One slot file dir/name into *out; 1 if it is valid.
static int read_one_slot(const char *dir, const char *name, struct omm_slot_def *out)
{
    char path[700];
    snprintf(path, sizeof path, "%s/%s", dir, name);
    if (access(path, R_OK) != 0) return 0;
    return parse_slot(path, out);
}

int omm_read_slot_dir(const char *dir, struct omm_slot_def *out, int max)
{
    DIR *d = opendir(dir);
    if (!d) return 0;
    char *names[32];
    int nn = 0;
    struct dirent *e;
    while ((e = readdir(d)) && nn < 32) {
        size_t l = strlen(e->d_name);
        if (l > 5 && !strcmp(e->d_name + l - 5, ".slot") && e->d_name[0] != '.') names[nn++] = strdup(e->d_name);
    }
    closedir(d);
    qsort(names, (size_t)nn, sizeof *names, by_name);
    int n = 0;
    for (int i = 0; i < nn; i++) {
        char path[512];
        snprintf(path, sizeof path, "%s/%s", dir, names[i]);
        free(names[i]);
        if (n >= max) continue;
        if (parse_slot(path, &out[n])) n++;
    }
    return n;
}

static int parse_slot(const char *path, struct omm_slot_def *out)
{
    char line[400];
    FILE *f = fopen(path, "r");
    if (!f) return 0;
    {
        struct omm_slot_def def;
        memset(&def, 0, sizeof def);
        while (fgets(line, sizeof line, f)) {
            trim(line);
            char *eq = strchr(line, '=');
            if (!eq || line[0] == '#') continue;
            *eq = 0;
            const char *k = line, *v = eq + 1;
            if (!strcmp(k, "name")) snprintf(def.name, sizeof def.name, "%s", v);
            else if (!strcmp(k, "page_dir")) snprintf(def.page_dir, sizeof def.page_dir, "%s", v);
            else if (!strcmp(k, "icon")) snprintf(def.icon_png, sizeof def.icon_png, "%s", v);
            else if (!strcmp(k, "page")) snprintf(def.page_png, sizeof def.page_png, "%s", v);
            else if (!strcmp(k, "start")) snprintf(def.start, sizeof def.start, "%s", v);
        }
        fclose(f);
        // a slot needs a name and an absolute page folder short enough for a socket address
        if (def.name[0] && def.page_dir[0] == '/' && strlen(def.page_dir) < 90) {
            *out = def;
            return 1;
        }
        fprintf(stderr, "modeslot: %s: needs name= and an absolute page_dir= (under 90 characters); ignored\n", path);
    }
    return 0;
}

// The Plugin Manager's slot, as before: its files next to this library, or the Plugin Manager app installed.
// The Plugin Manager's slot: its app (start script) or the Mode Slot addin (page.png) next to this library, or its app
// in pm_dir. Next to the library a page.png doesn't count where a tile.slot sits too: that folder is another addin's,
// with its own tile (MPC Cloud Sync 1.0-1.2 shipped its tile picture as page.png, and MENU got a second tile named
// "Plugin Manager" that opened MPC Cloud Sync's page).
int omm_plugin_manager_def(const char *so_folder, const char *pm_dir, const char *name, struct omm_slot_def *def)
{
    const char *dirs[2] = {so_folder, pm_dir};
    for (int i = 0; i < 2; i++) {
        if (!dirs[i] || !dirs[i][0]) continue;
        char page[256], start[256], own[256];
        snprintf(page, sizeof page, "%.230s/page.png", dirs[i]);
        snprintf(start, sizeof start, "%.230s/" APP_START, dirs[i]);
        snprintf(own, sizeof own, "%.230s/" OWN_TILE, dirs[i]);
        if (access(start, R_OK) != 0 && (access(page, R_OK) != 0 || (i == 0 && access(own, F_OK) == 0))) continue;
        memset(def, 0, sizeof *def);
        snprintf(def->name, sizeof def->name, "%s", name);
        snprintf(def->page_png, sizeof def->page_png, "%s", page);
        snprintf(def->icon_png, sizeof def->icon_png, "%.230s/icon.png", dirs[i]);
        snprintf(def->start, sizeof def->start, "%s", start);
        const char *d = getenv("OMM_PAGE_DIR");
        snprintf(def->page_dir, sizeof def->page_dir, "%s", d && *d && strlen(d) < 80 ? d : "/run/openmpc-page");
        return 1;
    }
    return 0;
}

static void mkdirs(const char *dir)
{
    char p[128];
    snprintf(p, sizeof p, "%s", dir);
    for (char *s = p + 1; *s; s++)
        if (*s == '/') { *s = 0; mkdir(p, 0755); *s = '/'; }
    mkdir(p, 0755);
}

// Tell each app its tile exists (it turns its phone page on when there is none).
static void mark_slots(const struct omm_slot_def *d, int n)
{
    for (int i = 0; i < n && i < (int)omm_nslots; i++) {
        mkdirs(d[i].page_dir);
        char path[160];
        snprintf(path, sizeof path, "%s/slot", d[i].page_dir);
        FILE *f = fopen(path, "w");
        if (f) {
            fprintf(f, "%#x %s\n", (unsigned)omm_slot_ids[i], omm_slots[i].name);
            fclose(f);
        }
    }
}

static int exe_is_mpc(void)
{
    char buf[512];
    ssize_t n = readlink("/proc/self/exe", buf, sizeof buf - 1);
    if (n <= 0) return 0;
    buf[n] = 0;
    const char *b = strrchr(buf, '/');
    b = b ? b + 1 : buf;
    return strcmp(b, "MPC") == 0;
}

static void start_all(const struct omm_slot_def *d, int n)
{
    for (int i = 0; i < n; i++) start_script(d[i].start);
}

__attribute__((constructor)) static void omm_init(void)
{
    if (getenv("OMM_DISABLE")) return;
    if (!exe_is_mpc()) return;

    char dir[512];
    so_dir(dir, sizeof dir);
    // One copy does the work: an earlier copy (another addin's) already made every slot and started every app.
    const char *owner = getenv("OMM_MULTISLOT");
    if (owner && *owner) {
        fprintf(stderr, "modeslot: %s handles the tiles; this copy (%s) does nothing\n", owner, dir[0] ? dir : "?");
        return;
    }
    setenv("OMM_MULTISLOT", dir[0] ? dir : "modeslot", 1);

    // The slots asked for: the Plugin Manager's, then the .slot files.
    uintptr_t base;
    uint8_t id[64];
    size_t len = 0;
    struct omm_slot_def want[OMM_MAX_SLOTS];
    int n = 0;
    const char *pm_name = "Plugin Manager";
    if (omm_plugin_manager_def(dir, PM_APP_DIR, pm_name, &want[0])) n = 1;
    // this library's own addin's tile ("tile.slot" beside it), then every registered one
    struct omm_slot_def more[OMM_MAX_SLOTS * 2];
    int m = 0;
    if (dir[0]) {
        char own[600];
        snprintf(own, sizeof own, "%s", dir);
        m += read_one_slot(own, OWN_TILE, more);
    }
    const char *sd = getenv("OMM_SLOTS_DIR");
    m += omm_read_slot_dir(sd && *sd ? sd : SLOTS_DIR, more + m, OMM_MAX_SLOTS * 2 - m);
    for (int k = 0; k < m && n < OMM_MAX_SLOTS; k++) {
        int dup = 0;
        for (int j = 0; j < n; j++) dup |= !strcmp(want[j].page_dir, more[k].page_dir);
        if (dup) continue;
        if (more[k].start[0] && access(more[k].start, R_OK) != 0) { // its app was removed
            fprintf(stderr, "modeslot: %s: %s is gone; no tile\n", more[k].name, more[k].start);
            continue;
        }
        want[n++] = more[k];
    }
    // Apps start whether or not their tile can be made on this firmware: without one they still serve their web page.
    if (omm_main_build_id(&base, id, sizeof id, &len) != 0) {
        say("refused: no build-id in the MPC binary%s%s", "", "");
        start_all(want, n);
        return;
    }
    char hex[2 * sizeof id + 1];
    for (size_t i = 0; i < len; i++) snprintf(hex + 2 * i, 3, "%02x", id[i]);

    for (size_t i = 0; i < sizeof profiles / sizeof profiles[0]; i++) {
        const struct omm_profile *p = &profiles[i];
        if (p->build_id_len != len || memcmp(p->build_id, id, len) != 0) continue;
        if (n == 0) {
            say("nothing to do: no app asked for a tile (%s)%s", hex, "");
            return;
        }
        omm_set_slots(want, n);
        const char *err = omm_install(base, p, 1);
        if (err) {
            say("refused (%s): %s", hex, err);
            start_all(want, n);
            return;
        }
        for (int k = 0; k < (int)omm_nslots; k++) {
            const char *pg = getenv("OMM_PAGE_PNG"), *ic = getenv("OMM_ICON_PNG");
            size_t png = p->image_from_memory.addr ? omm_load_slot_page(k, k == 0 && pg && *pg ? pg : want[k].page_png) : 0;
            size_t icon = p->mode_icon.addr ? omm_load_slot_icon(k, k == 0 && ic && *ic ? ic : want[k].icon_png) : 0;
            fprintf(stderr, "modeslot: installed: %s, slot %#x named \"%s\"%s%s, page folder %s, page %s (%zu bytes), icon %s (%zu bytes)\n",
                    p->label, (unsigned)omm_slot_ids[k], omm_slots[k].name, p->register_mode.addr ? ", controller of " : "",
                    p->register_mode.addr ? "Main Mode" : "", want[k].page_dir, png ? want[k].page_png : "none (placeholder)", png,
                    icon ? want[k].icon_png : "none", icon);
            if (p->menu_order.addr)
                fprintf(stderr, "modeslot: MENU grid may hold the slot (ModeMenuPage<p>Slot<s> = \"%s\")\n", omm_slots[k].name);
        }
        if ((int)omm_nslots < n)
            fprintf(stderr, "modeslot: only %u free mode slots: %d apps get no tile\n", (unsigned)omm_nslots, n - (int)omm_nslots);
        mark_slots(want, n);
        start_all(want, n);
        return;
    }
    say("refused: unknown MPC build-id %s%s", hex, "");
    start_all(want, n);
}
