# Server chat localization

Server notifications and the gear assistant support Chinese, Russian, and English.

## Language settings

The public server uses the China region (`CN`) for gateway, game server, and launcher.
Game notifications and launcher-started client templates use Chinese.
The admin console has its own language menu.

## Gear assistant

The assistant is disabled by default. When `gear_assistant_enabled` is on, open
the menu and select `1` (gear protection) or `3` (alcohol effects).
Common command aliases include the following.

| Command | Chinese | Russian | English |
| --- | --- | --- | --- |
| Menu | `帮助`, `菜单` | `помощь`, `меню` | `help`, `menu` |
| Features 1 / 3 | `过载` / `酒兴` | `защита` / `алкоголь` | `overload` / `drink` |
| Enable / disable | `开` / `关` | `вкл` / `выкл` | `on` / `off` |
| Status | `状态` | `статус` | `status` |
| Description | `说明` | `описание` | `info` |
| Back | `返回` | `назад` | `back` |

Commands are case-insensitive; `y` / `n` / `h` / `b` are action shortcuts.
For example, `过载 开`, `защита вкл`, and `overload on` enable gear protection.
Single actions apply to the selected feature; from the main menu they refer to
gear protection, while `назад` returns to the main menu.

## Coverage and resources

Fish-escape messages include the reason and available fish details.
`fish_escape_taunt=0` uses the client’s official reason templates. Keepnet-entry chat stays
disabled. Keepnet/release, gear-break, and public profile read errors in these interactions
are localized; other errors and the fish query assistant may still use Chinese.

Resources are embedded from `internal/gameserver/locales/chat.*.json` (stable IDs
in `chat_ids.go`) and `internal/i18n/locales/fish.*.json` / `items.*.json`.
They cover all 252 wiki fish and 231 item IDs, including starter gifts and trophies.
For loot boxes, 117 of the 8,215 in-stock shop items (1.42%) have translations
after excluding categories 55 and 73 and before checking wire eligibility.
Missing translations fall back to Chinese or the source name, then the ID.
Chinese requests preserve supplied names. Player messages and explicit loot-box
names stay unchanged; unnamed loot boxes use a localized generic name.
