# Notes for anyone changing MPC Cloud Sync

These notes are for people and coding agents working on this repository.

## Decisions

**Read DECISIONS.md before you start.** It records what was decided and why. When a new decision is made, or an old
one changes, update DECISIONS.md in the same commit. Put a question that isn't settled yet under "Open questions".

## Design for many, not for the sample

Every screen has to work with **many accounts, many folders, many files, and long names**, not just the two or three
in a sample. Someone can have seven OneDrive and Google Drive accounts, a dozen synced folders, thousands of waiting
changes, and folder names that are 60 characters long.

When you add or change a screen:

- **Anything that lists accounts, folders, files, changes, or problems scrolls.** Draw it with `u.list` (it clips
  the rows and their tap areas to the view and adds the scroll bar). Never draw such rows in a plain loop that adds
  to `y`.
- **Cards side by side don't grow without limit.** A row of cards (one per account, for example) is fine up to about
  three. Past that, switch to one row that opens a scrolling list. The "Sync to" row on the folder type screen is the
  pattern to copy.
- **Long names are shortened, never cut off or overlapping.** Use `TextIn` or `Ellipsize` with a box that leaves
  room for what's to the right (sizes, switches, chevrons). Paths are shortened from the middle with `fitPath`.
- **Big numbers fit.** Counts use thousands separators, and sizes go up to TB.
- **Empty and huge are both states.** Check what the screen says with nothing in it and with far more than fits.

## Check it

**Never run tests on a PC.** They run on GitHub first, and then on an MPC (see DECISIONS.md). Push the branch, and the
**Tests** workflow runs all of them. A run keeps two files for 14 days: `pictures`, which has every screen the tests
drew, and `mpc-tests`, which has the test programs for an MPC.

`TestStress` in `internal/ui/stress_test.go` draws every screen with seven accounts, seven folders, long names, and
very large counts. It always runs, and it fails when anything tappable lands outside the screen, which is what a
list that doesn't scroll does.

- **Add every new screen to `TestStress`**, including each step of a new flow.
- **Look at the pictures**, because the test can't see text that's cut off or overlapping:

  ```
  gh run download <run ID> -n pictures -D <folder>
  ```

## Before a release

Run [TESTPLAN.md](TESTPLAN.md) on a real MPC with the draft release, and record the results there. When you add a
feature or fix a bug that the automated tests can't cover, add a test to the plan in the same commit.

## Words

All text on the MPC, the website, and in the manual follows [STYLE.md](STYLE.md), which is based on the Microsoft
Writing Style Guide. **Read it before you write or change any of that text**, and update it when a name on a screen
changes. The product is "MPC Cloud Sync" in prose. There are two folder types: **Cloud Sync Folder**, which syncs both
ways, and **Backup Folder**, which copies one way.

## Secrets

The Google client secret is never committed. It's passed to `build.sh` from the environment. Before every commit,
check that `git grep -n -I 'GOC''SPX'` finds nothing (the quotes keep this line from matching itself).
