"""Config flow for GPU Usage."""

from typing import Any

from homeassistant.components import webhook
from homeassistant.config_entries import (
    ConfigEntry,
    ConfigFlow,
    ConfigFlowResult,
    OptionsFlow,
)
from homeassistant.const import CONF_WEBHOOK_ID
from homeassistant.core import HomeAssistant, callback
from homeassistant.helpers.network import NoURLAvailableError

from .const import DOMAIN


def _placeholders(hass: HomeAssistant, webhook_id: str) -> dict[str, str]:
    try:
        url = webhook.async_generate_url(hass, webhook_id, prefer_external=False)
    except NoURLAvailableError:
        path = webhook.async_generate_path(webhook_id)
        url = f"http://homeassistant.local:8123{path}"
    return {
        "address": url,
        "unix": f'sudo ./gpu-usage-agent install --url "{url}"',
        "windows": f'.\\gpu-usage-agent.exe install --url "{url}"',
    }


class GpuUsageConfigFlow(ConfigFlow, domain=DOMAIN):
    """Set up GPU Usage."""

    def __init__(self) -> None:
        """Choose the address that the agents will send to."""
        self._webhook_id = webhook.async_generate_id()

    async def async_step_user(
        self, user_input: dict[str, Any] | None = None
    ) -> ConfigFlowResult:
        """Show how to connect computers."""
        if user_input is not None:
            return self.async_create_entry(
                title="GPU Usage", data={CONF_WEBHOOK_ID: self._webhook_id}
            )
        return self.async_show_form(
            step_id="user",
            description_placeholders=_placeholders(self.hass, self._webhook_id),
        )

    @staticmethod
    @callback
    def async_get_options_flow(config_entry: ConfigEntry) -> OptionsFlow:
        """Return the options flow."""
        return GpuUsageOptionsFlow()


class GpuUsageOptionsFlow(OptionsFlow):
    """Show the commands again, to connect more computers."""

    async def async_step_init(
        self, user_input: dict[str, Any] | None = None
    ) -> ConfigFlowResult:
        """Show how to connect computers."""
        if user_input is not None:
            return self.async_create_entry(data={})
        return self.async_show_form(
            step_id="init",
            description_placeholders=_placeholders(
                self.hass, self.config_entry.data[CONF_WEBHOOK_ID]
            ),
        )
