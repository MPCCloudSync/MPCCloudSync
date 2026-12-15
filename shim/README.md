# Mode slot shim (vendored, with the multi-tile change)

This is `modeslot/src` from [open-mpc/plugin-manager](https://github.com/open-mpc/plugin-manager) (MIT, see LICENSE),
with the change in `../upstream/0001-modeslot-host-up-to-three-tiles-from-one-shim-.slot-.patch` applied: one shim
hosts up to three MENU tiles, and an addin asks for one with a `.slot` file. It is vendored so this repo builds on its
own; once the change is merged upstream, build from there instead (`SHIM_SRC=../plugin-manager/modeslot/src ./build.sh`).

The firmware profiles (`profiles_a64.h`, `profiles_a32.h`) are upstream's: MPC OS 3.10.1.12 on Gen2, Gen1 MPC and
Force. Any other build is refused and the Cloud Sync service then runs without a tile (its phone page turns on).
