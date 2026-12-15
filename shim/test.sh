#!/bin/sh
# Run the mode slot shim's tests for both architectures under qemu-user (no Docker needed).
# Needs aarch64-linux-gnu-gcc, arm-linux-gnueabihf-gcc and qemu-user-static.
set -eu
cd "$(dirname "$0")"
F='-O2 -Wall -Wextra -std=gnu11 -fPIC -fvisibility=hidden'
aarch64-linux-gnu-gcc $F -mbranch-protection=standard -Wl,--build-id test_modeslot.c test_arch_a64.c modeslot.c arch_a64.c page_host.c hook.S test_fake.S -o /tmp/modeslot-t64
qemu-aarch64-static -L /usr/aarch64-linux-gnu /tmp/modeslot-t64 2>/dev/null | tail -1
arm-linux-gnueabihf-gcc $F -marm -Wl,--build-id test_modeslot.c test_arch_a32.c modeslot.c arch_a32.c hooks_a32.c page_host.c test_fake_a32.S -o /tmp/modeslot-t32
qemu-arm-static -L /usr/arm-linux-gnueabihf /tmp/modeslot-t32 2>/dev/null | tail -1
