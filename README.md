# GPU Usage for Home Assistant

Shows how busy each GPU is, in percent, for any number of Linux, Windows and Mac computers.

> **Beta:** this is an early version, so expect changes and the occasional bug. Please
> [report problems](https://github.com/kylerobi/ha-gpu-usage/issues).

![A dashboard with the GPUs of three computers](images/dashboard.png)

It has two parts:

- **The integration** runs in Home Assistant and adds a device for each computer, with one usage sensor per GPU.
- **The agent** is a small program that runs on each computer and sends its usage to Home Assistant. It opens no ports and needs no MQTT broker.

## What it can read

| System | GPUs | Needs |
| --- | --- | --- |
| Linux | NVIDIA | NVIDIA's driver with `nvidia-smi` |
| Linux | AMD | the `amdgpu` driver |
| Linux | Intel | the `i915` or `xe` driver, on a kernel that reports GPU time per program |
| Windows 10 (1709) and newer | all brands | a WDDM 2.0 driver or newer |
| macOS | Apple, Intel and AMD | nothing |

The number is the usage of the GPU's busiest part, such as 3D, compute or video, as in Windows Task Manager. A GPU that can't be read shows as unknown. A GPU that a virtual machine uses exclusively has to be read inside that virtual machine.

On laptops with an NVIDIA GPU that turns itself off, the agent doesn't wake it. While something keeps it on, regular checks can delay it from turning off again. A longer `--interval` helps.

## Set up

You need Home Assistant 2026.12 or newer. Do step 1 once, then steps 2 to 5 for each computer.

### 1. Add the integration to Home Assistant

HACS is built into Home Assistant as the **Marketplace** since 2026.11.

1. Open GPU Usage in the Marketplace with this button and install it:

   [![Open this repository in the Marketplace](https://my.home-assistant.io/badges/hacs_repository.svg)](https://my.home-assistant.io/redirect/hacs_repository/?owner=kylerobi&repository=ha-gpu-usage&category=integration)

   Or open the **Marketplace**, choose **Custom repositories** from its menu, and add `https://github.com/kylerobi/ha-gpu-usage` as an **Integration**.
2. Restart Home Assistant.
3. Add the integration with this button, then press **Submit**. The address in the window only works after that.

   [![Add the integration](https://my.home-assistant.io/badges/config_flow_start.svg)](https://my.home-assistant.io/redirect/config_flow_start/?domain=gpu_usage)

   Or go to **Settings > Devices & services > Add integration** and choose **GPU Usage**.

To install by hand instead, copy `custom_components/gpu_usage` into the `custom_components` folder in your Home Assistant config folder, then continue with the restart.

### 2. Copy the install command

In Home Assistant, go to **Settings > Devices & services**, select **GPU Usage**, and select the gear in the **GPU Usage** row. Copy the whole line for the computer's system. It is longer than the box, so triple-click it to select all of it.

![The window with the install commands, opened with the gear](images/connect-a-computer.png)

### 3. Download the agent

Do this on the computer that has the GPU. If that's a server whose GPU is passed through to a virtual machine, do it in that virtual machine.

**Linux**, in a terminal:

```
curl -fLO https://github.com/kylerobi/ha-gpu-usage/releases/latest/download/gpu-usage-agent-linux.zip
unzip gpu-usage-agent-linux.zip
```

**Windows and Mac:** download the file from the [latest release](https://github.com/kylerobi/ha-gpu-usage/releases/latest) and unpack it.

| Computer | File |
| --- | --- |
| Linux | `gpu-usage-agent-linux.zip` |
| Linux on ARM | `gpu-usage-agent-linux-arm.zip` |
| Windows | `gpu-usage-agent-windows.zip` |
| Windows on ARM | `gpu-usage-agent-windows-arm.zip` |
| Mac with an Apple chip | `gpu-usage-agent-mac-apple-silicon.zip` |
| Mac with an Intel chip | `gpu-usage-agent-mac-intel.zip` |

### 4. Run the install command

Open a terminal in the folder with the unpacked agent. On Windows, open PowerShell as administrator. On a Mac, run this first, because macOS blocks downloaded programs that it doesn't know:

```
xattr -d com.apple.quarantine gpu-usage-agent
```

Then paste the line you copied in step 2 and press Enter. It looks like this, with your own address:

| System | Command |
| --- | --- |
| Linux and Mac | `sudo ./gpu-usage-agent install --url "ADDRESS"` |
| Windows | `.\gpu-usage-agent.exe install --url "ADDRESS"` |

It lists the computer's GPUs and ends with **Installed. The agent is running and starts with this computer.** You can delete the downloaded files after that.

### 5. Check that it works

Open **Settings > Devices & services > GPU Usage** in Home Assistant. The computer is listed there, with one sensor for each GPU. Play a game or a video on it, and the percentage goes up within about 10 seconds. A GPU that nothing uses shows 0%.

If something went wrong, see [If the install doesn't work](#if-the-install-doesnt-work).

## Updates

The agent updates itself. When you update the integration, each agent downloads the same version from this repository's releases within a few minutes and restarts.

- **If an update doesn't work:** when the new version keeps crashing, the agent switches back to the version it had before and waits for the next one.
- **If you install an older version of the integration:** the agents keep the newer version they have.

Agents from version 0.1.0 can't do this yet. Download the new version and run its `install` command once. It keeps the address, so `--url` isn't needed.

### Turn automatic updates off

Run this on the computer that has the agent, not in Home Assistant. The agent keeps its address and other settings.

**Linux and Mac**, in a terminal:

```
sudo gpu-usage-agent install --auto-update=false
```

**Windows**, in PowerShell as administrator:

```
& "C:\Program Files\GPU Usage Agent\gpu-usage-agent.exe" install --auto-update=false
```

To update that agent later, [download the new version](#3-download-the-agent) and run its `install` command. The address isn't needed again. To turn automatic updates back on, run the command above with `--auto-update=true`.

### Betas

To try new versions early, open **GPU Usage** in the Marketplace and choose **Include pre-releases** from its menu. Betas can have bugs. Choose **Exclude pre-releases** to stop getting them.

## Agent commands

After the install, run these from any folder. On Linux and Mac, the program is `sudo gpu-usage-agent`, such as `sudo gpu-usage-agent check`. On Windows, it is `& "C:\Program Files\GPU Usage Agent\gpu-usage-agent.exe"` in PowerShell as administrator.

| Command | What it does |
| --- | --- |
| `check` | shows the GPUs and their usage now. |
| `install --url ADDRESS` | installs, updates or changes the agent |
| `install --interval 5` | sets the seconds between reports, 2 to 300. The default is 10. |
| `uninstall` | removes the agent and its settings |

## If the install doesn't work

The install command tests the connection first. If it fails, it says why and installs nothing, so you can fix the problem and run it again.

| Message | What to do |
| --- | --- |
| Home Assistant doesn't accept this address | Copy the line again with the gear in Home Assistant. Setting up the integration again makes a new address, and the old one stops working. |
| Can't reach Home Assistant | Replace the part of the address before `/api/webhook/` with the one you use to open Home Assistant at home, such as `http://192.168.1.10:8123`. |
| Can't reach Home Assistant, "no such host" | Some Linux computers can't find names that end in `.local`. Use Home Assistant's IP address, as above, and reserve that address for it in your router. |
| The address redirects somewhere else | Start the address with `https://`. |
| Run this with sudo | Put `sudo` in front of the command. |
| Open PowerShell or Terminal as administrator | Right-click PowerShell in the Start menu and choose **Run as administrator**. |

- The computer must be on your home network. Reports that come in through a public address, such as `https://home.example.com`, can be refused even if you are at home. Use the local address.
- Home Assistant's HTTPS certificate must be one that the computer trusts. Otherwise use the `http://` address.
- If a GPU shows as unknown, run the [`check` command](#agent-commands), which shows what the agent can read.
- On Linux, install `unzip` with your package manager if it's missing.
- For the agent's messages, use `journalctl -u gpu-usage-agent` on Linux, `/var/log/gpu-usage-agent.log` on a Mac, and `C:\ProgramData\GPU Usage Agent\agent.log` on Windows.

Sensors become unavailable when a computer is off, asleep or away.

## Privacy

The agent sends the computer's name, its system, the GPUs' names and their usage to your Home Assistant, and nothing anywhere else. To update itself, it downloads the new version from GitHub. The address in the install command works like a password, so keep it private.

## Build the agent

With Go installed, run `scripts/build.sh`. The files go to `dist/`.
