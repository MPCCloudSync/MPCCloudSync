# Build MPC Cloud Sync from source

To install and use MPC Cloud Sync, follow the setup guide at **https://mpccloudsync.com/setup.html**. This page explains how to build MPC Cloud Sync from source, optionally with your own Microsoft and Google app registrations.

Release builds include both registrations:

| Service | ID | Owner |
|---|---|---|
| Microsoft | `9f63e653-16af-4d94-af00-cbf1e3802864`, named MPC Cloud Sync, for any work or school tenant and personal accounts | MPC Cloud Sync's Microsoft Entra tenant |
| Google | In the release binaries, named MPC Cloud Sync, External, `drive.file` scope | MPC Cloud Sync's Google Cloud project, in production |

Both are public clients: the MPC holds an ID but no password. Google also issues a client secret to TV and limited-input device clients, but it doesn't treat that secret as confidential on a device. Even so, the secret isn't in this repository. Pass it when you build.

## Build

You need:

- Go 1.24, and a POSIX shell (on Windows, Git Bash).
- Optionally, `arm-linux-gnueabihf-gcc` and `aarch64-linux-gnu-gcc`, to build the C helper from `helper/nsmount.c`. Without them, the build uses the copies in `helper/`, built from the same source.

```
MPCCLOUDSYNC_MS_CLIENT_ID=...          # default: the release registration above
MPCCLOUDSYNC_GOOGLE_CLIENT_ID=... \
MPCCLOUDSYNC_GOOGLE_CLIENT_SECRET=... \
  ./build.sh 1.3.0
```

The build writes `dist/MPCCloudSync-<version>.zip`. Its one folder is the Cloud Sync tile, for first- and second-generation MPCs. To test the tile's install, repair and uninstall, enter `sh launcher/test.sh`. To run the other tests on Linux, enter `go test -race ./...`. The FUSE tests need root and `/dev/fuse`.

On an MPC, the `client_id`, `google_client_id` and `google_client_secret` settings in `/data/mpc-addins/mpccloudsync/config.json` override the built-in IDs. After you change them, restart the service with `systemctl restart mpccloudsync`.

## Make a release build on GitHub

Release builds are made by GitHub Actions (`.github/workflows/release.yml`), so the Google client secret doesn't have to be on anyone's computer. You need write access to the repository.

1. Once per repository, save the Google client ID and secret as Actions secrets. Each command asks for the value:

   ```
   gh secret set MPCCLOUDSYNC_GOOGLE_CLIENT_ID
   gh secret set MPCCLOUDSYNC_GOOGLE_CLIENT_SECRET
   ```

2. Push a build tag on the commit to build:

   ```
   git tag build-1.3.0
   git push origin build-1.3.0
   ```

GitHub runs all the tests, including the FUSE tests, builds the zip, and attaches it to a draft release that only people with write access can see. Try the draft's zip on an MPC before you publish it. When you publish it, commit the files in the build's `website-files` artifact to `docs/` on `main`. They hold the zip's checksum for the installer and the update check.

To build again after a fix, delete the build tag and push it on the new commit. The new draft replaces the old one. A published release is never replaced.

## Create a Microsoft registration

For Microsoft's instructions, see [Register an application](https://learn.microsoft.com/en-us/entra/identity-platform/quickstart-register-app) and [the device code flow](https://learn.microsoft.com/en-us/entra/identity-platform/v2-oauth2-device-code).

1. In the Microsoft Entra admin center, go to **App registrations** and select **New registration**.
   - For **Supported account types**, select **Any Entra ID tenant + personal Microsoft accounts**.
   - Leave **Redirect URI** empty.
2. Go to **Authentication** > **Settings** and turn on **Allow public client flows**. QR code sign-in fails without it.
3. Go to **API permissions** > **Add a permission** > **Microsoft Graph** > **Delegated permissions**, and add `Files.ReadWrite`, `User.Read` and `offline_access`.
4. On the **Overview** page, copy the **Application (client) ID**.

Users in other organizations can't approve a new multitenant app from an unverified publisher. Their administrator has to approve it, or the publisher has to be verified through the Microsoft AI Cloud Partner Program. Personal accounts aren't affected.

## Create a Google registration

For Google's instructions, see [OAuth 2.0 for TV and limited-input device applications](https://developers.google.com/identity/protocols/oauth2/limited-input-device).

1. In the Google Cloud console, create a project, and enable the **Google Drive API** for it. Sign-in works without the API, but every Drive request then fails with "accessNotConfigured".
2. In **Google Auth Platform**, set up the branding, with the app name, support email, home page and privacy policy links. Set the audience to **External**, and publish the app to **In production**. In testing, sign-ins expire after 7 days.
3. In **Data Access**, add the `.../auth/drive.file` scope. It isn't a sensitive scope, so the app needs no scope review.
4. Go to **Clients** > **Create client** and select **TVs and Limited Input devices**. Copy the client ID and secret.

The device flow allows only `drive.file`, `drive.appdata` and the sign-in scopes. So with Google, MPC Cloud Sync works only with the files it creates: MPC folders, in `MPCCloudSync/<device>/` in the user's Drive. With `drive.file`, the app also can't read the My Drive folder itself, so MPC Cloud Sync refers to it as `root`.
