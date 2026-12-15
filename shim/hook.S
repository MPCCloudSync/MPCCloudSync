// The four hook entries. Each one ends by running the original function through its trampoline
// (omm_*_tramp_addr), so MPC's own code does the work; they only add to it or change arguments.
    .text

// The slots' ModeIDs are in omm_slot_ids (0-terminated); x9 is free at a function entry (not an argument register).

// 1. getModeName(ModeID id) -> juce::String (sret in x8). For one of the slots it runs the original
// first: stock MPC has no name for a slot, so a name there means something else owns it, and the
// shim stands aside for good (omm_yield = 1, that name is returned). Otherwise, and unless it has
// already stood aside, it builds juce::String(omm_slot_names[i]) into *x8 (the empty string the
// original built uses a shared static, so nothing leaks) and returns x8 in x0, as the original does.
    .p2align 2
    .globl omm_hook
    .hidden omm_hook
    .type omm_hook, %function
omm_hook:
    bti     c
    adrp    x16, omm_slot_ids
    add     x16, x16, :lo12:omm_slot_ids
    mov     x9, #0
0:  ldr     w17, [x16, x9, lsl #2]
    cbz     w17, 1f                     // the end of the list: not one of ours
    cmp     w0, w17
    b.eq    9f
    add     x9, x9, #1
    b       0b
9:  paciasp
    stp     x29, x30, [sp, #-32]!
    mov     x29, sp
    stp     x19, x20, [sp, #16]
    mov     x19, x8
    mov     x20, x9
    adrp    x16, omm_tramp_addr
    ldr     x16, [x16, :lo12:omm_tramp_addr]
    blr     x16                         // the original, for the slot: x8 = x19 still
    ldr     x0, [x19]                   // juce::String's text pointer
    cbz     x0, 2f
    ldrb    w1, [x0]
    cbz     w1, 2f
    adrp    x16, omm_yield              // a name we did not give: someone else's slot
    mov     w1, #1
    str     w1, [x16, :lo12:omm_yield]
    b       3f
2:  adrp    x16, omm_yield
    ldr     w16, [x16, :lo12:omm_yield]
    cbnz    w16, 3f
    mov     x0, x19
    adrp    x1, omm_slot_names
    add     x1, x1, :lo12:omm_slot_names
    ldr     x1, [x1, x20, lsl #3]
    adrp    x16, omm_ctor
    ldr     x16, [x16, :lo12:omm_ctor]
    blr     x16
3:  mov     x0, x19
    ldp     x19, x20, [sp, #16]
    ldp     x29, x30, [sp], #32
    autiasp
    ret
1:  adrp    x16, omm_tramp_addr
    ldr     x16, [x16, :lo12:omm_tramp_addr]
    br      x16
    .size omm_hook, . - omm_hook

// 2. registerMode(manager x0, ModeID w1, Mode *x2). If MPC or another mod registers one of the slots itself,
// the shim stands aside (omm_yield = 1). Runs the original; when w1 == omm_alias_from and the shim has
// not stood aside, runs it again for (x0, id, x2) for every slot id (straight to the original: not counted).
    .p2align 2
    .globl omm_reg_hook
    .hidden omm_reg_hook
    .type omm_reg_hook, %function
omm_reg_hook:
    bti     c
    paciasp
    stp     x29, x30, [sp, #-48]!
    mov     x29, sp
    stp     x19, x20, [sp, #16]
    stp     x21, x22, [sp, #32]
    mov     x19, x0
    mov     w20, w1
    mov     x21, x2
    adrp    x16, omm_slot_ids
    add     x16, x16, :lo12:omm_slot_ids
5:  ldr     w17, [x16], #4
    cbz     w17, 6f
    cmp     w1, w17
    b.ne    5b
    adrp    x16, omm_yield
    mov     w17, #1
    str     w17, [x16, :lo12:omm_yield]
6:  adrp    x16, omm_reg_tramp_addr
    ldr     x16, [x16, :lo12:omm_reg_tramp_addr]
    blr     x16
    adrp    x16, omm_alias_from
    ldr     w16, [x16, :lo12:omm_alias_from]
    cmp     w20, w16
    b.ne    2f
    mov     x22, #0
7:  adrp    x16, omm_yield
    ldr     w16, [x16, :lo12:omm_yield]
    cbnz    w16, 2f
    adrp    x16, omm_slot_ids
    add     x16, x16, :lo12:omm_slot_ids
    ldr     w1, [x16, x22, lsl #2]
    cbz     w1, 2f
    mov     x0, x19
    mov     x2, x21
    adrp    x16, omm_reg_tramp_addr
    ldr     x16, [x16, :lo12:omm_reg_tramp_addr]
    blr     x16
    add     x22, x22, #1
    b       7b
2:  ldp     x21, x22, [sp, #32]
    ldp     x19, x20, [sp, #16]
    ldp     x29, x30, [sp], #48
    autiasp
    ret
    .size omm_reg_hook, . - omm_reg_hook

// 3. Touch UI mode change: omm_mode_hook_c in page_host.c.

// 4. juce::ImageCache::getFromMemory(data x0, size w1) -> Image (x8). If one of the slots is the current
// mode (omm_cur_active) and (x0, w1) is MPC's placeholder picture: with a live frame from its app (omm_live_img),
// return that Image (one more reference: *x8 = img, refcount at img + 8); otherwise, with that slot's page.png
// loaded (omm_png_data, kept current by the page host), load it instead. Touches only x16/x17/x9 besides the arguments.
    .p2align 2
    .globl omm_img_hook
    .hidden omm_img_hook
    .type omm_img_hook, %function
omm_img_hook:
    bti     c
    adrp    x16, omm_yield
    ldr     w16, [x16, :lo12:omm_yield]
    cbnz    w16, 4f
    adrp    x16, omm_cur_active
    ldr     w16, [x16, :lo12:omm_cur_active]
    cbz     w16, 4f
    adrp    x16, omm_dummy_size
    ldr     w16, [x16, :lo12:omm_dummy_size]
    cmp     w1, w16
    b.ne    4f
    adrp    x16, omm_dummy_data
    ldr     x16, [x16, :lo12:omm_dummy_data]
    cmp     x0, x16
    b.ne    4f
    adrp    x16, omm_live_img
    ldr     x16, [x16, :lo12:omm_live_img]
    cbz     x16, 7f
    str     x16, [x8]
    add     x16, x16, #8
8:  ldaxr   w17, [x16]                  // refcount += 1 (x9 is free at a function entry)
    add     w17, w17, #1
    stlxr   w9, w17, [x16]
    cbnz    w9, 8b
    mov     x0, x8
    ret
7:  adrp    x17, omm_png_size
    ldr     w17, [x17, :lo12:omm_png_size]
    cbz     w17, 4f
    adrp    x16, omm_png_data
    ldr     x0, [x16, :lo12:omm_png_data]
    mov     w1, w17
4:  adrp    x16, omm_img_tramp_addr
    ldr     x16, [x16, :lo12:omm_img_tramp_addr]
    br      x16
    .size omm_img_hook, . - omm_img_hook

// 5. MENU icon lookup (ModeID w0) -> Image (x8). For a slot with an icon loaded:
// getFromMemory(omm_icon_datas[i], omm_icon_sizes[i]) through its original code (it keeps x8 and returns it
// in x0, like the lookup). Otherwise run the lookup. Touches only x16/x17/x9 besides the arguments.
    .p2align 2
    .globl omm_icon_hook
    .hidden omm_icon_hook
    .type omm_icon_hook, %function
omm_icon_hook:
    bti     c
    adrp    x16, omm_yield
    ldr     w16, [x16, :lo12:omm_yield]
    cbnz    w16, 5f
    adrp    x16, omm_slot_ids
    add     x16, x16, :lo12:omm_slot_ids
    mov     x9, #0
6:  ldr     w17, [x16, x9, lsl #2]
    cbz     w17, 5f
    cmp     w0, w17
    b.eq    7f
    add     x9, x9, #1
    b       6b
7:  adrp    x16, omm_icon_sizes
    add     x16, x16, :lo12:omm_icon_sizes
    ldr     w17, [x16, x9, lsl #2]
    cbz     w17, 5f
    adrp    x16, omm_icon_datas
    add     x16, x16, :lo12:omm_icon_datas
    ldr     x0, [x16, x9, lsl #3]
    mov     w1, w17
    adrp    x16, omm_img_tramp_addr
    ldr     x16, [x16, :lo12:omm_img_tramp_addr]
    br      x16
5:  adrp    x16, omm_icon_tramp_addr
    ldr     x16, [x16, :lo12:omm_icon_tramp_addr]
    br      x16
    .size omm_icon_hook, . - omm_icon_hook

// omm_call_sret(fn, a0, a1, out): fn(a0, a1) with its result object at out (x8).
    .p2align 2
    .globl omm_call_sret
    .hidden omm_call_sret
    .type omm_call_sret, %function
omm_call_sret:
    bti     c
    paciasp
    stp     x29, x30, [sp, #-16]!
    mov     x29, sp
    mov     x16, x0
    mov     x0, x1
    mov     x1, x2
    mov     x8, x3
    blr     x16
    ldp     x29, x30, [sp], #16
    autiasp
    ret
    .size omm_call_sret, . - omm_call_sret
    .section .note.GNU-stack, "", %progbits
