# First login and Sengu Welcome

After the installation, the computer starts Sengu. If you encrypted the disk, type the disk passphrase first. Then log in with the user name and password that you chose in the installer.

## Sengu Welcome

At your first login, the **Sengu Welcome** window opens. It helps you set up the computer in a few steps. You can skip each step.

![Sengu Welcome: Set up as new, Restore from a backup, or Skip setup.](../../cmd/sengu-welcome/testdata/1-welcome-1440x900.png)

On the first page, choose one of these:

- **Set up as new**: go through the steps below.
- **Restore from a backup**: bring back a computer from its Sengu backup. See [Restore on a new computer](backup.md#restore-on-a-new-computer). Only an administrator sees this choice, and only on a new computer.
- **Move from another Linux**: bring your files, apps and Wi-Fi networks from Ubuntu, Fedora, openSUSE, Arch Linux or Omarchy, from the archive that `sengu migrate` wrote. See [Move to Sengu from another Linux](move-from-linux.md). Only an administrator sees this choice, and only on a new computer.
- **Skip setup**: close the window. You can open it again later.

Click **Continue** to go to the next step. Click **Skip** to leave a step as it is. Click **Go back** to go to the previous step.

## The steps

| Step | What you do |
|---|---|
| **Language** | Choose the language of the system. It applies to every user of the computer. Only an administrator can change it. |
| **Network** | Choose a Wi-Fi network and type its password. With a network cable, you are already online. You can continue without a network. |
| **Appearance** | Choose the dark look (the default) or a light one. The desktop changes as soon as you pick one, so you can compare them. **Continue** keeps your choice; **Skip** and **Go back** put the earlier look back. On sway, i3 and niri only apps change. |
| **Layout**, **Workflow**, **Launcher** | On COSMIC only. **Layout** places the panel and the dock. **Workflow** and **Launcher** show how COSMIC works; they change nothing. |
| **Accessibility** | Make the screen easier to read: a larger display scale, or larger text. |
| **Apps** | Choose a browser and other apps to install from Flathub. This step needs a network. |
| **Shortcuts** | The most important keys. Click **Show all shortcuts** for the full list. |
| **Ready** | What Sengu set up. If you changed the language, click **Log out** to use it. |

If you skip the **Apps** step because there is no network, Sengu reminds you at your next login.

The apps install in the background, while you go through the other steps. The **Ready** step shows how many are done. You can click **Finish** before they are done:

- A notification says that the apps are still installing.
- Another notification tells you when they are done, or which apps did not install.
- If you open the **Apps** page of Sengu System in the meantime, it shows **Installing your apps…** with the progress. It opens the usual page when the apps are done.

Do not log out until the apps are done: logging out stops the installation. If you do, Sengu reminds you about the apps at your next login.

## Languages

Sengu System, Sengu Welcome, the installer and the update icon are translated into Italian and Spanish. They use the language of the system, which you choose in the **Language** step. The new language starts at your next login. In every other language they show English.

![Sengu System in Italian: the Updates page.](../../cmd/sengu-system/testdata/i18n-it-updates-1100x720.png)

To translate Sengu into your language:

1. Add the language code, for example `fr`, to [`pkg/i18n/po/LINGUAS`](../../pkg/i18n/po/LINGUAS).
2. In the repository, run `go run ./tools/i18n update`. This makes the file `fr.po` in each folder under `pkg/i18n/po/`.
3. Translate each `msgstr` in those files. Keep `%s`, `%d` and the other `%` codes as they are.
4. Run `go run ./tools/i18n check`. It shows each text that is still missing.
5. Open a pull request.

When you change a text in the code, run `go run ./tools/i18n update` again and translate the new texts.

## Open Sengu Welcome again

Sengu Welcome opens only at the first login of each user. To open it again:

1. Press [[Super+Escape]] to open the Sengu menu.
2. Type `welcome` and press Enter. Or choose **Welcome**.

You can also open one step from a terminal, for example `sengu welcome apps`. The steps are `apps`, `language`, `network`, `appearance`, `accessibility` and `shortcuts`.

## Next steps

- Learn the keys of your desktop: [Desktops, the Sengu menu and keys](desktops.md).
- Install more apps: [Apps](apps.md).
- Set up backups: [Backup and restore](backup.md).
