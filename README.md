> [!IMPORTANT]
> **Development disclosure:** orbit-launcher was coded by Claude under human
> direction.

<div align="center">

<img src="docs/images/orbit-banner.jpg" alt="Orbit Launcher: the Orbit ring of planets over the sunrise, with LAUNCHER beneath it" width="100%" />

<h3>
  <a href="https://tomlawesome.github.io/orbit-site/">Website</a>
  &nbsp;&nbsp;·&nbsp;&nbsp;
  <a href="https://github.com/tomlawesome/orbit-launcher/security/policy">Report a vulnerability</a>
  &nbsp;&nbsp;·&nbsp;&nbsp;
  <a href="https://github.com/tomlawesome/orbit-launcher/blob/main/LICENSE">Licence</a>
</h3>

<p>
  <strong>orbit-launcher</strong><br />
  The part of Orbit that sets it up and looks after it on your server.
</p>

<br />

<img src="docs/images/launcher-menu.png" alt="The launcher's opening screen: a starfield, the Orbit mark, and the menu: Install, Update, Configure, Repair, Maintenance, Remove and Exit" width="92%" />

<br /><br />

<img src="docs/images/launcher-notice.png" alt="Before an install: a note from Orbit's author, a reading timer, and a phrase to type before it goes ahead" width="45%" />
&nbsp;
<img src="docs/images/launcher-update.png" alt="Updating an existing install: the folder, the installed and new versions, where the backup goes, and a yes or no before anything changes" width="45%" />

</div>

## What it is

orbit-launcher is the full-screen terminal program that installs, updates,
repairs and removes Orbit on the server that hosts it. Orbit's install line
downloads it, checks it and starts it for you.

## What you need

- **A Linux server.** Orbit's download script stops on any other system, and
  on anything but 64-bit x86 or arm64. Orbit itself is built for 64-bit x86
  (amd64) only for now, so use amd64. The launcher is tested by installing
  Orbit on Ubuntu and on Fedora.
- **Docker with Compose v2.** Plus `curl`, `openssl`, `tar`, `sha256sum`,
  `base64` and GNU `timeout`, which most Linux systems already have.
- **A normal user account that can use Docker.** The launcher refuses to run
  as root, with or without `sudo`.
- **Memory.** The launcher counts 6 GiB for Standard: Orbit's 2 GiB and the
  malware scanner's 4 GiB memory limits. The database and the system need
  memory on top of that. Documents adds a 1 GiB attachment reader, 7 GiB in
  all. The launcher reads the machine's total memory on Linux and will not
  start Documents when it is under 7 GiB. It never blocks Standard.
- **Ports.** Orbit listens on port 3000 on every network interface unless
  you change `ORBIT_PORT` or `ORBIT_BIND_ADDRESS` in `.env-orbit`. Put an
  HTTPS reverse proxy in front of it. Never expose Orbit directly to the
  internet. [Installing Orbit](https://github.com/tomlawesome/orbit/blob/main/docs/installing.md)
  covers the proxy.
- **Disk.** No minimum is documented. If Orbit fails to start, the installer
  reports the free space on the install folder and on Docker's data folder.
- **Internet access** to GitHub (the install files and the launcher's
  update check), to GitHub's container registry (ghcr.io, for Orbit's image)
  and to Docker Hub (for the database, scanner and attachment-reader
  images). While Orbit runs, the scanner also downloads its signature
  updates. Set `ORBIT_LAUNCHER_NO_UPDATE_CHECK` to any non-empty value to
  skip the launcher's update check.

## Install, then claim

The short version. [Installing Orbit](https://github.com/tomlawesome/orbit/blob/main/docs/installing.md)
has the full requirements and explains the sign-in questions. Its menu and
profile names are those of Orbit's plain installer, not the launcher's.

1. Set up the HTTPS reverse proxy for Orbit's public address first
   (Installing Orbit covers its settings). The claim link opens that
   address, so it must already reach Orbit on port 3000.
2. Make an empty folder for Orbit and open a terminal in it. The launcher
   works on the folder it is started from.
3. Run the install line from Installing Orbit. It checks the signed release
   and starts the launcher.
4. Choose **Install**, then a profile: **Standard** or **Documents**. The
   Agent and Full rows show "not yet".
5. Read the note about Orbit's state and risks. After a 20-second countdown, and once you have scrolled to the end,
   type `I've read this and I understand` to go on.
6. Watch the install run in the launcher's console. Orbit then asks for its
   settings (its public address, how people sign in) in that console, or briefly hands you the terminal to answer.
7. On the final screen, the address shows as **alive** and **unclaimed**.
   Choose **Get into Orbit** to open the claim link, or **Copy claim link**
   if the server has no browser (your terminal must allow clipboard writes). Whoever opens the link first creates the
   first administrator, so open it yourself. If no link shows, run
   `docker compose --env-file .env-orbit logs orbit-app` in the folder and
   open the link Orbit printed.

After that, export a recovery bundle, as Installing Orbit explains.

## Update, Repair and Maintenance

Run the install line again from the Orbit folder and choose:

- **Update** checks first and changes nothing until you agree. It shows the
  folder, the version you have, the version you would get, and where the
  backup goes and how much room it needs. If you say yes, Orbit stops for a
  few minutes while a backup is taken and checked, then starts on the new
  version. If the new version is not healthy within five minutes, the update
  puts the old version back, with your settings and data as they were. If an
  update is interrupted, choose Update again: the launcher says what carrying
  on would do before it starts.
- **Repair** runs the deployment's own `scripts/repair.sh` to diagnose it
  and shows what a fix would do. It changes nothing until you agree, and
  offers only the actions the plan proposes. It cannot yet start services
  that failed to start: issue #256 in the launcher's GitLab project.
- **Maintenance** closes Orbit to everyone but administrators, or reopens
  it, by running the deployment's own `scripts/start-maintenance.sh` and
  `scripts/end-maintenance.sh`. Closing asks for a notice for the
  maintenance page and, if you like, when Orbit will be back (a length like
  `45m` or `2h`, or a clock time like `22:30` in the server's time zone), then
  confirms before it starts. Reopening works even when you can't sign in. It
  needs an Orbit release that ships those scripts; an older one points you
  to Update.

## What Remove deletes

Remove works in two steps, and the launcher runs only the first.

1. **Stand down** (the launcher runs this after you confirm). It runs
   `docker compose down`: it stops Orbit and removes its containers and
   network. It deletes no files, no data volumes and no images.
2. **The removal command** (you decide whether to run it). The launcher
   shows a command and offers to copy it, but never runs it. It deletes
   the data volumes (the database, with its mail, and the documents and
   scanner volumes) and Orbit's own files, named one by one from the list
   Orbit keeps in the folder, `.orbit-files`:
   `(cd <your Orbit folder> && { test ! -e .env-orbit || docker compose --env-file .env-orbit down -v; } && sudo rm -rf -- docker-compose.yml … .orbit-files && { test ! -d config || sudo rmdir -- config; } && { test ! -d scripts || sudo rmdir -- scripts; }) && sudo rmdir -- <your Orbit folder>`.
   If it stops part way, you can run it again: it skips `docker compose`
   once `.env-orbit` is gone, and each folder that is already gone.
   `rmdir` removes a folder only when it is empty, so `backups/`,
   `orbit-install-backups/` and anything else you put there stay, and the
   folder stays while they are in it. The screen names what is left. It
   cannot be undone. It leaves Docker images alone.

If the folder is the root folder or your home folder, the command is the
same but never removes the folder itself.

A folder without `.orbit-files` (or with one the launcher refuses to read,
which the screen says) gets the whole-folder command instead:
`docker compose … down -v && sudo rm -rf <your Orbit folder>`, which also
deletes backups and anything else there. For the root or home folder it
offers only the data-volume half. Removing the data volumes matters: a
database volume left behind makes a later install stop.

Remove acts only on the Orbit found in the folder you start the launcher
in.

## Upgrades and backups

[Upgrades and backups](https://github.com/tomlawesome/orbit/blob/main/docs/upgrades-and-backups.md)
explains the backup an update takes, how to make your own and how to restore.

## Options

`orbit-launcher --version` prints its version. `orbit-launcher --licences`
prints the licences of what it includes. `ORBIT_LAUNCHER_NO_ANIMATION`, set
to any non-empty value, skips the opening animation.

## For contributors

The launcher is not currently taking outside code changes: see
[CONTRIBUTING.md](CONTRIBUTING.md). Build it with
`go build ./cmd/orbit-launcher` and test it with `go test -race ./...`.
[docs/releasing.md](docs/releasing.md) says how releases are made and
[docs/implementation-plan.md](docs/implementation-plan.md) describes the
code. Orbit builds and signs the launcher with each Orbit release; this
repository holds its source, tests and version tags.

`TestLive_UpdateExistingDeployment` (build tag `live`, #331) updates a
deployment somebody else installed and leaves it running, for Orbit's upgrade
cell (ai/orbit#1666). It is skipped unless `ORBIT_LIVE_EXISTING_DIR` is set;
then `ORBIT_RELEASE_MANIFEST`, `ORBIT_LAUNCHER_LIVE_BINARY` and
`ORBIT_LAUNCHER_INSTALL_SCRIPT_PATH` (or `_URL`) are required, and
`ORBIT_LAUNCHER_LIVE_RAW_LOG` is optional. See issue #331 for the interface.
