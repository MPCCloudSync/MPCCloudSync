#!/bin/sh
# MPC runs this on its 64-bit build (launcher.json "file64"): second-generation MPCs, MPC Live III and MPC XL.
exec /bin/sh "${AZ0X_SCRIPT_SRCDIR:-$(dirname "$0")}/launch.sh" aarch64
