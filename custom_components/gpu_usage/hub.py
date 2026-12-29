"""Receives the agents' reports and keeps track of computers and GPUs."""

from collections.abc import Callable
from dataclasses import dataclass, field
from http import HTTPStatus
from typing import Any

from aiohttp.web import Request, Response, json_response
import probatio as vol

from homeassistant.config_entries import ConfigEntry
from homeassistant.core import CALLBACK_TYPE, HomeAssistant, callback
from homeassistant.helpers import device_registry as dr
from homeassistant.helpers.event import async_call_later
from homeassistant.helpers.storage import Store
from homeassistant.util.json import json_loads

from .const import DOMAIN, MAX_BODY, MAX_COMPUTERS, MAX_GPUS

_TEXT = vol.All(str, vol.Length(min=1, max=200))
REPORT_SCHEMA = vol.Schema(
    {
        vol.Required("version"): int,
        vol.Required("host_id"): _TEXT,
        vol.Required("hostname"): _TEXT,
        vol.Required("os"): _TEXT,
        vol.Required("agent"): _TEXT,
        vol.Required("interval"): vol.All(int, vol.Range(min=1, max=3600)),
        vol.Required("gpus"): vol.All(
            [
                vol.Schema(
                    {
                        vol.Required("id"): _TEXT,
                        vol.Required("name"): _TEXT,
                        vol.Required("usage"): vol.Any(
                            None, vol.All(vol.Any(int, float), vol.Range(min=0, max=100))
                        ),
                    },
                    extra=vol.REMOVE_EXTRA,
                )
            ],
            vol.Length(max=MAX_GPUS),
        ),
    },
    extra=vol.REMOVE_EXTRA,
)

SYSTEMS = {"linux": "Linux", "windows": "Windows", "darwin": "macOS"}


def store(hass: HomeAssistant) -> Store[dict[str, Any]]:
    """Return where the known computers are saved."""
    return Store(hass, 1, DOMAIN)


@dataclass
class Computer:
    """A computer that runs the agent."""

    name: str
    system: str
    agent: str
    gpus: dict[str, str]
    usage: dict[str, float | None] = field(default_factory=dict)
    online: bool = False
    cancel_timeout: CALLBACK_TYPE | None = None


class Hub:
    """All computers that report to this Home Assistant."""

    def __init__(
        self, hass: HomeAssistant, entry: ConfigEntry, version: str
    ) -> None:
        """Start without computers."""
        self.hass = hass
        self.entry = entry
        self.version = version
        self.computers: dict[str, Computer] = {}
        self.add_gpu: Callable[[str, str], None] | None = None
        self._listeners: dict[tuple[str, str], CALLBACK_TYPE] = {}
        self._store = store(hass)

    async def async_load(self) -> None:
        """Bring back the computers known before a restart."""
        for host_id, saved in (await self._store.async_load() or {}).items():
            self.computers[host_id] = Computer(**saved)

    def _to_save(self) -> dict[str, Any]:
        return {
            host_id: {
                "name": computer.name,
                "system": computer.system,
                "agent": computer.agent,
                "gpus": dict(computer.gpus),
            }
            for host_id, computer in self.computers.items()
        }

    @callback
    def async_listen(
        self, host_id: str, gpu_id: str, listener: CALLBACK_TYPE
    ) -> CALLBACK_TYPE:
        """Call the listener when a GPU's usage or connection changes."""
        self._listeners[host_id, gpu_id] = listener

        @callback
        def stop() -> None:
            self._listeners.pop((host_id, gpu_id), None)

        return stop

    @callback
    def _notify(self, host_id: str) -> None:
        for (listener_host, _), listener in list(self._listeners.items()):
            if listener_host == host_id:
                listener()

    async def async_handle(
        self, hass: HomeAssistant, webhook_id: str, request: Request
    ) -> Response:
        """Handle a report. The agent needs the "ok" to know that it arrived."""
        body = await request.read()
        if len(body) > MAX_BODY:
            return json_response(
                {"ok": False}, status=HTTPStatus.REQUEST_ENTITY_TOO_LARGE
            )
        try:
            report = REPORT_SCHEMA(json_loads(body))
        except ValueError, vol.Invalid:
            return json_response({"ok": False}, status=HTTPStatus.BAD_REQUEST)
        if (
            report["host_id"] not in self.computers
            and len(self.computers) >= MAX_COMPUTERS
        ):
            return json_response({"ok": False}, status=HTTPStatus.INSUFFICIENT_STORAGE)
        self.async_update(report)
        # Agents update themselves to this version if theirs is older
        return json_response({"ok": True, "version": self.version})

    @callback
    def async_update(self, report: dict[str, Any]) -> None:
        """Take over a report."""
        host_id = report["host_id"]
        details = {
            "name": report["hostname"],
            "system": SYSTEMS.get(report["os"], report["os"]),
            "agent": report["agent"],
            "gpus": {gpu["id"]: gpu["name"] for gpu in report["gpus"]},
        }
        computer = self.computers.get(host_id)
        if computer is None:
            computer = self.computers[host_id] = Computer(**details)
            changed = True
        else:
            changed = any(getattr(computer, key) != details[key] for key in details)
            for key, value in details.items():
                setattr(computer, key, value)
        computer.usage = {gpu["id"]: gpu["usage"] for gpu in report["gpus"]}
        computer.online = True
        if changed:
            self._store.async_delay_save(self._to_save, 5)
            self._update_device(host_id, computer)

        if computer.cancel_timeout:
            computer.cancel_timeout()
        # A single lost report doesn't make the sensors unavailable
        computer.cancel_timeout = async_call_later(
            self.hass, report["interval"] * 3 + 5, self._timed_out(host_id)
        )
        if self.add_gpu:
            for gpu_id in computer.gpus:
                if (host_id, gpu_id) not in self._listeners:
                    self.add_gpu(host_id, gpu_id)
        self._notify(host_id)

    def _timed_out(self, host_id: str) -> Callable[[Any], None]:
        @callback
        def timed_out(_now: Any) -> None:
            if computer := self.computers.get(host_id):
                computer.cancel_timeout = None
                computer.online = False
                self._notify(host_id)

        return timed_out

    @callback
    def _update_device(self, host_id: str, computer: Computer) -> None:
        dr.async_get(self.hass).async_get_or_create(
            config_entry_id=self.entry.entry_id,
            identifiers={(DOMAIN, host_id)},
            name=computer.name,
            model=f"{computer.system} computer",
            sw_version=computer.agent,
        )

    @callback
    def async_forget(self, host_id: str) -> None:
        """Remove a computer. It comes back if its agent still reports."""
        if computer := self.computers.pop(host_id, None):
            if computer.cancel_timeout:
                computer.cancel_timeout()
            self._store.async_delay_save(self._to_save, 5)

    async def async_close(self) -> None:
        """Stop waiting for reports."""
        for computer in self.computers.values():
            if computer.cancel_timeout:
                computer.cancel_timeout()
        await self._store.async_save(self._to_save())
