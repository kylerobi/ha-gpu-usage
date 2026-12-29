"""GPU Usage: how busy each GPU is on Linux, Windows and Mac computers."""

from homeassistant.components import webhook
from homeassistant.config_entries import ConfigEntry
from homeassistant.const import CONF_WEBHOOK_ID, Platform
from homeassistant.core import HomeAssistant
from homeassistant.helpers.device_registry import DeviceEntry

from .const import DOMAIN
from .hub import Hub, store

type GpuUsageConfigEntry = ConfigEntry[Hub]

PLATFORMS = [Platform.SENSOR]


async def async_setup_entry(hass: HomeAssistant, entry: GpuUsageConfigEntry) -> bool:
    """Start receiving reports."""
    hub = Hub(hass, entry)
    await hub.async_load()
    entry.runtime_data = hub
    await hass.config_entries.async_forward_entry_setups(entry, PLATFORMS)
    webhook.async_register(
        hass,
        DOMAIN,
        "GPU Usage",
        entry.data[CONF_WEBHOOK_ID],
        hub.async_handle,
        local_only=True,
        allowed_methods=["POST"],
    )
    return True


async def async_unload_entry(hass: HomeAssistant, entry: GpuUsageConfigEntry) -> bool:
    """Stop receiving reports."""
    webhook.async_unregister(hass, entry.data[CONF_WEBHOOK_ID])
    entry.runtime_data.add_gpu = None
    if not await hass.config_entries.async_unload_platforms(entry, PLATFORMS):
        return False
    await entry.runtime_data.async_close()
    return True


async def async_remove_entry(hass: HomeAssistant, entry: GpuUsageConfigEntry) -> None:
    """Forget every computer when the integration is deleted."""
    await store(hass).async_remove()


async def async_remove_config_entry_device(
    hass: HomeAssistant, entry: GpuUsageConfigEntry, device: DeviceEntry
) -> bool:
    """Let people delete a computer."""
    for domain, host_id in device.identifiers:
        if domain == DOMAIN:
            entry.runtime_data.async_forget(host_id)
    return True
