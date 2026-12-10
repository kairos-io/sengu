# Updates

Sengu updates as one piece. The computer keeps two systems on its disk: the one you use and the previous one. Sengu installs an update beside the system you use, so nothing you use changes during the update. The new system starts at the next restart. The system you used until then becomes the previous system, and the older one is removed.

Only an administrator can install updates. Every user can look for them.

Open the page: press [[Super+Escape]] and choose **Update**.

![The Updates page: the installed version, automatic updates, other releases and the previous system.](../../cmd/sengu-system/testdata/updates-auto-off-1100x720.png)

## Install a new release

When a new release is ready, the update icon in the panel tells you.

1. Open the **Updates** page.
2. Click **Check now** to look for a new release.
3. If the page says **Sengu vX is available**, click **Install vX**.
4. Wait for the installation to finish. You can use the computer in this time.
5. Click **Restart now**, or restart later.

The new version starts at the next restart. Until then, the page says **Version vX is installed and starts at the next restart**.

In a terminal, `sengu` shows the installed and the latest release. `sengu upgrade` installs the latest release.

If the new system does not start, the computer starts the previous system instead. To go back to the previous system yourself, see [Go back to the previous system](rollback.md).

## Install automatic updates

Automatic updates are off by default. When they are on, Sengu looks for a new release each day and installs it in the background. Sengu does not restart the computer: the new version starts at your next restart. After an automatic update, a notification has a **Restart** button.

To turn automatic updates on:

1. Open the **Updates** page.
2. Next to **Install updates automatically**, click **Turn on**.

In a terminal, use `sengu update auto on`. `sengu update auto status` shows the last run.

An automatic update does not run in these cases:

- The connection is metered, for example a phone hotspot.
- The computer is on battery, and the battery is below 30%.
- You went back to the previous version. Sengu does not install that version again. It installs the next newer release.
- You installed an older release yourself (see below).

## Install another release

Under **Other releases**, the page lists the other releases for your desktop. Click **Install** to install one.

> When you install an older release, Sengu stays on it. It does not offer newer releases until you install the latest release again.

## Development builds

Releases are the tested versions of Sengu. A development build is made from the main branch of Sengu, the newest changes of the developers. It is not tested like a release, and it can break. Use it only to try new work. Use Releases for a computer that you need.

Development builds are not available on the Trusted Boot edition, on the agent image, or on a system that Sengu does not update (a system without a Sengu release file).

To choose development builds:

1. Open **Sengu System**, then **About**.
2. Next to **Developer options**, click **Turn on**. This changes only your own settings.
3. Open the **Updates** page. It now shows a **Channel** section.
4. Click **Main (development builds)**.
5. Read the message, then click **Use development builds**. An administrator must give a password.

![The Updates page on the Main channel.](../../cmd/sengu-system/testdata/updates-channel-main.png)

On the Main channel, the page shows the version as a name like `main-12-20261210-3f01840`, with the words **development build**. A newer build has a larger number after `main-`. When a newer build is ready, the panel icon tells you, and the page says **A newer development build is ready**. Click **Install** and the name of the build, then restart, as for a release.

Automatic updates work on the Main channel too. They install only a newer development build, never a release.

If you switch the desktop on the Main channel (`sengu switch`, or **Desktop & image** in Sengu System), Sengu installs the latest release of the other desktop. The next check then offers the development build of that desktop.

A new development build appears only when a change to the main branch changes the image. A change to the documents does not make one. A build takes a long time, and the changes that come in while it runs go together into the next build, so one build can contain many changes and the numbers can skip. If no new build appears for some days, nothing is wrong.

To go back to releases:

1. Open **Sengu System**, then **Updates**.
2. In **Channel**, click **Releases**.
3. If the page asks **Return to releases?**, click **Install** and the release name. This release is older than the development build, but your files and settings stay. To stay on development builds, click **Stay on development builds**.
4. Restart the computer when the installation finishes.

Sengu does not install a release over a development build by itself. You must choose it.

In a terminal, `sengu update channel main` and `sengu update channel releases` change the channel. `sengu update channel` shows it. `sengu upgrade` installs what the channel offers.

![The Developer options row on the About page.](../../cmd/sengu-system/testdata/about-developer-options.png)

## The history

Under **History**, the page lists the updates and the restarts into the previous system.

## The boot menu

The boot menu lets you start the previous system or the recovery system. It is hidden: the computer starts the system at once, straight to the Sengu logo.

- To open the menu once, hold [[Shift]] or press [[Esc]] while the computer starts.
- After an update that does not start, the menu shows by itself, and the computer starts the previous system.

To show the menu at every start:

1. Open **Sengu System**, then **Updates**.
2. In **Boot menu**, next to **Show the boot menu at start**, click **Show**.

To hide it again, click **Hide**. Only an administrator can change it. In a terminal, use `sengu boot-menu show` or `sengu boot-menu hide`.

On the Trusted Boot edition the computer starts with systemd-boot, which this setting does not change.

## Firmware updates

Sengu also updates the firmware of the computer and of its devices: for example the disks, USB devices, Thunderbolt docks and the system firmware. The firmware comes from the Linux Vendor Firmware Service (LVFS).

The **Firmware** section of the **Updates** page lists the devices that can get firmware updates. When an update is ready, the device shows **Version X is available**.

1. Click **Update** next to the device.
2. Read the message, then confirm.
3. Wait until the update is written. Do not turn off the computer or remove the device.
4. If the page asks **Restart to finish the firmware update?**, click **Restart**.

> Some firmware is written while the computer starts. The computer can restart more than once and show its own update screen. Do not turn off the computer.

Sengu cannot restart while a firmware update is written. It tells you to try again when the update is done.

When a firmware update is ready, a notification tells you. Click **Open Sengu System** to see it.

Some firmware updates turn Secure Boot back on. If the computer then does not start Sengu, turn Secure Boot off in the firmware setup.

On the Trusted Boot edition, Sengu does not update the system firmware (UEFI). It updates the other devices.

## App updates

Your apps from Flathub update separately. When app updates are ready, the **Updates** page shows a line, for example **3 app updates**. Click it to open the [Apps](apps.md#update-your-apps) page.
