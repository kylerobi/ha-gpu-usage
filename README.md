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

HACS is built into Home Assistant as the **Marketplace** since 2026.11. GPU Usage needs Home Assistant 2026.12 or newer.

[![Open this repository in the Marketplace](https://my.home-assistant.io/badges/hacs_repository.svg)](https://my.home-assistant.io/redirect/hacs_repository/?owner=kylerobi&repository=ha-gpu-usage&category=integration)

1. Select the button above, or open the **Marketplace**, choose **Custom repositories** from its menu, and add `https://github.com/kylerobi/ha-gpu-usage` as an **Integration**. Install **GPU Usage** and restart Home Assistant.

   To install by hand instead, copy `custom_components/gpu_usage` into the `custom_components` folder in your Home Assistant config folder, then restart.
2. Go to **Settings > Devices & services > Add integration** and choose **GPU Usage**. Submit the form. It shows the install commands for the agent, and the integration's **Configure** button shows them again.
3. On each computer, download the agent from the [latest release](https://github.com/kylerobi/ha-gpu-usage/releases/latest) and unpack it:

   | Computer | File |
   | --- | --- |
   | Linux | `gpu-usage-agent-linux.zip` |
   | Windows | `gpu-usage-agent-windows.zip` |
   | Mac with an Apple chip | `gpu-usage-agent-mac-apple-silicon.zip` |
   | Mac with an Intel chip | `gpu-usage-agent-mac-intel.zip` |

   For Linux and Windows on ARM, use the files that end in `-arm.zip`.
4. Open a terminal in that folder and run the install command:

   Linux and Mac:

   ```
   sudo ./gpu-usage-agent install --url "ADDRESS"
   ```

   Windows, in PowerShell as administrator:

   ```
   .\gpu-usage-agent.exe install --url "ADDRESS"
   ```

The computer appears in Home Assistant within a few seconds. The agent starts with the computer from then on. Linux needs systemd for this.

On a Mac, if macOS says that it can't check the agent, run `xattr -d com.apple.quarantine gpu-usage-agent` in the same folder first.

## Agent commands

| Command | What it does |
| --- | --- |
| `check` | shows the GPUs and their usage now. Use `sudo` on Linux to count every user's programs. |
| `install --url ADDRESS` | installs, updates or changes the agent |
| `install --interval 5` | sets the seconds between reports, 2 to 300. The default is 10. |
| `uninstall` | removes the agent and its settings |

### Updates

The agent updates itself. When you update the integration, each agent downloads the same version from this repository's releases within a few minutes and restarts. Agents never go back to an older version. If a new version keeps stopping, the agent returns to the previous one.

Agents from version 0.1.0 can't do this yet. Download the new version and run its `install` command once. It keeps the address, so `--url` isn't needed.

To update an agent by hand instead, run `install --auto-update=false` on that computer.

### Betas

To try new versions early, open **GPU Usage** in the Marketplace and choose **Include pre-releases** from its menu. Betas can have bugs. Choose **Exclude pre-releases** to stop getting them.

## If a computer doesn't show up

- The install command checks the connection and says what is wrong.
- The computer must be on your home network. Reports from the internet are refused.
- Home Assistant's HTTPS certificate must be one that the computer trusts. Otherwise use the `http://` address.
- For the agent's messages, use `journalctl -u gpu-usage-agent` on Linux, `/var/log/gpu-usage-agent.log` on a Mac, and `C:\ProgramData\GPU Usage Agent\agent.log` on Windows.

Sensors become unavailable when a computer is off, asleep or away.

## Privacy

The agent sends the computer's name, its system, the GPUs' names and their usage to your Home Assistant, and nothing anywhere else. To update itself, it downloads the new version from GitHub. The address in the install command works like a password, so keep it private.

## Build the agent

With Go installed, run `scripts/build.sh`. The files go to `dist/`.
