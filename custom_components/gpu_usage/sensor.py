"""A usage sensor for each GPU."""

from homeassistant.components.sensor import SensorEntity, SensorStateClass
from homeassistant.const import PERCENTAGE
from homeassistant.core import HomeAssistant, callback
from homeassistant.helpers.device_registry import DeviceInfo
from homeassistant.helpers.entity_platform import AddConfigEntryEntitiesCallback

from . import GpuUsageConfigEntry
from .const import DOMAIN
from .hub import Hub


async def async_setup_entry(
    hass: HomeAssistant,
    entry: GpuUsageConfigEntry,
    async_add_entities: AddConfigEntryEntitiesCallback,
) -> None:
    """Add the known GPUs now and new ones when they first report."""
    hub = entry.runtime_data
    added: dict[tuple[str, str], GpuUsageSensor] = {}

    @callback
    def add_gpu(host_id: str, gpu_id: str) -> None:
        key = (host_id, gpu_id)
        if key in added and not added[key].removed:
            return  # still being added
        added[key] = GpuUsageSensor(hub, host_id, gpu_id)
        async_add_entities([added[key]])

    for host_id, computer in hub.computers.items():
        for gpu_id in computer.gpus:
            add_gpu(host_id, gpu_id)
    hub.add_gpu = add_gpu


class GpuUsageSensor(SensorEntity):
    """How busy one GPU is."""

    _attr_has_entity_name = True
    _attr_should_poll = False
    _attr_translation_key = "usage"
    _attr_native_unit_of_measurement = PERCENTAGE
    _attr_state_class = SensorStateClass.MEASUREMENT
    _attr_suggested_display_precision = 0

    def __init__(self, hub: Hub, host_id: str, gpu_id: str) -> None:
        """Set up the sensor."""
        self._hub = hub
        self._host_id = host_id
        self._gpu_id = gpu_id
        self.removed = False
        computer = hub.computers[host_id]
        self._attr_unique_id = f"{host_id}_{gpu_id}_usage"
        self._attr_translation_placeholders = {"gpu": computer.gpus[gpu_id]}
        self._attr_device_info = DeviceInfo(
            identifiers={(DOMAIN, host_id)},
            name=computer.name,
            model=f"{computer.system} computer",
            sw_version=computer.agent,
        )

    async def async_added_to_hass(self) -> None:
        """Follow the GPU's reports."""
        self.async_on_remove(
            self._hub.async_listen(
                self._host_id, self._gpu_id, self.async_write_ha_state
            )
        )

    async def async_will_remove_from_hass(self) -> None:
        """Allow the GPU to be added again."""
        self.removed = True

    @property
    def available(self) -> bool:
        """Return if the computer is on and still has this GPU."""
        computer = self._hub.computers.get(self._host_id)
        return computer is not None and computer.online and self._gpu_id in computer.usage

    @property
    def native_value(self) -> float | None:
        """Return the usage."""
        computer = self._hub.computers.get(self._host_id)
        return computer.usage.get(self._gpu_id) if computer else None
