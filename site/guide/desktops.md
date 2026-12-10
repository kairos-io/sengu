# Desktops, the Sengu menu and keys

Sengu has four desktops. Each desktop has the same Sengu features on the same keys. The desktops are different in how they arrange your windows.

| Desktop | How it works |
|---|---|
| **COSMIC** | Windows go where you put them. It has a panel, a dock, a settings app and an app store. Choose it if you are new to Linux. |
| **niri** | New windows open to the right, and you scroll through them. Noctalia adds a bar, a dock, a launcher and a control center. |
| **Sway** | Windows tile next to each other, on Wayland. You use the keyboard for most things. |
| **i3** | Windows tile next to each other, on the X server. You use the keyboard for most things. |

To change to another desktop, see [Desktop and image](desktop-and-image.md).

## The Sengu menu

Press [[Super+Escape]] to open the Sengu menu. Super is the key with the Windows logo. On COSMIC, you can also click the Sengu mark at the left of the top panel. Press [[Super+Escape]] again to close the menu.

![The Sengu menu: quick settings, one-tap actions and recent items.](../../cmd/sengu-launcher/testdata/launcher-empty.png)

The menu is a panel over your windows. It stays ready in the background, so it opens at once. When you open it, it shows three groups:

- **Quick settings**: switches for **Wi-Fi**, **Bluetooth**, **Do not disturb** and **Dark style**, and bars for the volume and the screen brightness. **Wi-Fi**, **Bluetooth**, the volume bar and the brightness bar show only if the computer has them.
- One-tap actions: **Screenshot**, **Clipboard**, **Emoji**, **Lock** and **Power**.
- **Recent**: the last items that you opened. On the live desktop, **Install Sengu** is the first item.

### Find and open an item

1. Start to type. The menu searches your apps, the pages of [Sengu System](sengu-system.md), the actions and the switches. It also knows related words, for example `wifi` for **Wi-Fi**.
2. Press the up and down arrow keys to move to an item. The first result is in **Best match**.
3. Press Enter to open the item.

If no installed app has the name that you typed, the menu also shows up to three apps from Flathub. Press Enter on one to see it in the [Apps](apps.md) page of Sengu System.

The menu uses the language of your session. You can type the name in that language or in English.

### Keys in the menu

| Keys | What they do |
|---|---|
| Up and down arrows, [[Ctrl+N]], [[Ctrl+P]] | Move to the next or the previous item. |
| Enter | Open the item. |
| Tab | Show more actions of the item. For an app, these are the actions of its desktop entry. For a switch, this is the page with its settings. |
| Space | Turn the selected switch on or off. |
| Left and right arrows | Change the selected bar by 5 percent. |
| Escape | Cancel a question to confirm. Then clear the text. If the text is empty, close the menu. |

You can also click an item. You can click a switch to turn it on or off. If you change to another window, the menu closes.

### Power actions

Type `power` to see **Lock**, **Log out**, **Suspend**, **Restart** and **Power off**. You can also click **Power** in the one-tap actions. **Log out**, **Restart** and **Power off** can lose your work, so the menu asks first. Press Enter on the action. The menu shows **Press ↵ again to power off** (or the same words for the other action). Press Enter again to continue. Press Escape or move to another item to cancel.

### What you can find

| Item | What it opens |
|---|---|
| Your apps | The app. |
| **Install apps** | The [Apps](apps.md) page of Sengu System. |
| **Network**, **Bluetooth**, **Printers**, **Users**, **Disks**, **Backup**, **Updates**, **Apps**, **Security**, **Extensions**, **Compatibility**, **Desktop & image**, **About** | The same page of [Sengu System](sengu-system.md). On the live desktop, only the pages that work without an installed system. **Look & feel** shows only on COSMIC. |
| **Take a screenshot**, **Screenshot of an area or window** | A screenshot of the whole screen, or of an area or a window. |
| **Emoji** | The emoji picker. It copies the emoji that you choose. |
| **Night light** | A warmer screen in the evening. Not on COSMIC. |
| **Clipboard history** | The clipboard history. |
| **Check for updates** | The [Updates](updates.md) page of Sengu System. |
| **Recovery key** | The [Security](security.md) page of Sengu System. Only on an encrypted disk. |
| **Welcome** | [Sengu Welcome](first-login.md) again. |
| **Keyboard shortcuts** | The keyboard shortcut sheet and the link to this guide. |
| **Screen reader** | The screen reader. Only on COSMIC and niri. |
| **Lock**, **Log out**, **Suspend**, **Restart**, **Power off** | The power actions. The live desktop has no **Lock**. |

When an update is ready, **Recent** shows an item that names the new version of Sengu. It opens the [Updates](updates.md) page of Sengu System.

If the menu cannot start, [[Super+Escape]] shows a plain list of the same entries. Type a part of a name and press Enter.

## Keys on every desktop

These keys are the same on the four desktops.

| Keys | What they do |
|---|---|
| [[Super+Escape]] | Open the Sengu menu. |
| [[Alt+Tab]] | Switch to another app. See [Switch between apps and windows](#switch-between-apps-and-windows). |
| [[Alt+`]] | Switch between the windows of one app. |
| [[Super+;]] | Open the emoji picker. |
| [[Super+Ctrl+V]] | Open the clipboard history. |
| [[Super+Alt+L]] | Lock the screen. |
| [[Super+Alt+BackSpace]] | Turn do not disturb on or off. |

On Sway, i3 and COSMIC, the clipboard history keeps your last 200 copies in memory until you log out. It does not keep the passwords that a password manager copies.

## Switch between apps and windows

Press [[Alt+Tab]] to go back to the app that you used before. Release both keys, and that app is in front.

To choose another app, keep Alt pressed. The switcher opens in the middle of the screen.

![The switcher: the apps in a row, and the windows of the selected app under them.](../../cmd/sengu-switcher/testdata/switcher-previews.png)

- The top row shows your open apps, as large icons. The app that you used last is first. The dots under an icon show how many windows the app has.
- The bottom row shows the windows of the selected app, with a picture, the title and the workspace of each window.
- A line at the bottom shows the keys that you can use.

While you keep Alt pressed:

| Keys | What they do |
|---|---|
| Tab | Select the next app. |
| Shift+Tab | Select the previous app. |
| Left and right arrows | Select the previous or the next app. In the window row, select the previous or the next window. |
| Down arrow, or the key above Tab | Go to the window row. |
| Up arrow | Go back to the app row. |
| W | Close the selected window. |
| Q | Quit the selected app. This closes all its windows. |
| Escape | Close the switcher, and stay in the window that you were in. |

Release Alt to go to the selected app or window. You can also click an app or a window.

Press [[Alt+`]] to switch between the windows of the app that you are in. The ` key is the key above Tab. On some keyboards, for example Italian and Spanish keyboards, that key shows another character. The switcher uses the key in the same place.

### Why a card shows an icon

On COSMIC, the switcher can take a picture of every window, also of a window on another workspace.

On Sway, i3 and niri, the switcher can take a picture of a window only when the window is on the screen. If a window was not on the screen since you logged in, its card shows the app icon. For example, a window on another workspace that you did not open yet shows the icon. Go to the window one time, and the next time the switcher shows its picture.

The pictures stay in memory. The switcher does not write them to the disk, and it forgets them when you log out.

## Keys on Sway, i3 and niri

| Keys | What they do |
|---|---|
| [[Super+F1]] | Show all the keyboard shortcuts of the desktop. |
| [[Super+Enter]] | Open a terminal. |
| [[Super+D]] | Open an app. |
| [[Super+Shift+Q]] | Close the window. |
| [[Super+Shift+E]] | Open the power menu. |
| [[Super+Alt+N]] | Turn the night light on or off. |
| [[Super+BackSpace]] | Close the newest notification. |
| [[Super+Shift+BackSpace]] | Close all notifications. |
| [[Super+Ctrl+BackSpace]] | Show the last closed notification. On niri, the notification history. |
| [[Print]] | Take a screenshot. |

On Sway and i3, [[Super+N]] opens the Wi-Fi menu, [[Super+Shift+A]] the audio output and [[Super+Shift+B]] Bluetooth. On niri, [[Super+S]] opens the control center.

The night light makes the screen warmer from 20:00 to 07:00.

## Keys on COSMIC

COSMIC keeps most of its own keys.

| Keys | What they do |
|---|---|
| [[Super]] | Open the launcher. |
| [[Super+T]] | Open a terminal. |
| [[Super+Q]] | Close the window. |
| [[Super+W]] | Show the workspaces. |
| [[Super+A]] | Show the app library. |
| [[Super+Shift+Escape]] | Log out. |
| [[Print]] | Take a screenshot. |

On COSMIC, the Sengu quick settings are at the right of the top panel. They hold Wi-Fi, Bluetooth, the keyboard layout and the dark style. They also hold do not disturb, the brightness, the volume and the power actions. Close a notification with a click.

## Find every key

To see all the keys of your desktop, open the Sengu menu and choose **Keyboard shortcuts**. On Sway, i3 and niri, you can also press [[Super+F1]].

Sengu System's **Keyboard shortcuts** page also lists them, with a search field. In a terminal, type `sengu system shortcuts`.

## Your own keyboard shortcuts

On Sway, i3 and niri, you can add keys of your own that run a command, for example [[Super+Shift+T]] to open a terminal in a folder.

1. Open Sengu System and choose **Keyboard shortcuts**.
2. Click **Add shortcut…**.
3. Type a name and the command, for example `flatpak run org.gnome.Nautilus`. The command runs as it would in a terminal.
4. Click the **Keys** box and press the keys. Use at least one of [[Super]], [[Ctrl]] or [[Alt]].
5. Click **Save**. The shortcut works at once.

A key that the desktop or another of your shortcuts already uses is refused, and the page says what uses it. You cannot change or turn off the desktop's own keys here. Each user has their own shortcuts. To change or remove one, use **Change…** or **⋯** on its row.

After you change to a different desktop, the page marks each shortcut whose keys the new desktop uses, and that shortcut works again when you give it other keys.

On COSMIC, the page lists the keys and has a button that opens COSMIC Settings, where you add your own shortcuts.

## The update icon

A Sengu icon in the panel tells you when a new release is ready. Its menu shows the state of the updates and opens Sengu System. The icon is not on the live desktop. See [Updates](updates.md).
