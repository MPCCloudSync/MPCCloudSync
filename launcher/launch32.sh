#!/bin/sh
# MPC runs this on its 32-bit build (launcher.json "file32"): first-generation MPCs and Force.
exec /bin/sh "${AZ0X_SCRIPT_SRCDIR:-$(dirname "$0")}/launch.sh" armv7
