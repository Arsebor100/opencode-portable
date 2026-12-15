# OpenCode Portable

**Portable OpenCode runtime for Windows** — OpenCode из одного `.exe`,
без установки Node.js, Git и прочего: с флешки, временно без следов
или постоянной домашней установкой.

Один `.exe`, внутри уже лежит OpenCode. Модель по умолчанию — бесплатная
**Big Pickle**, настройка не нужна. Каждый запуск — **новый чат**.

## Запуск в одну команду (любой ПК, в этом же окне)

В PowerShell (полная ссылка — основной вариант):

```powershell
irm https://raw.githubusercontent.com/Arsebor100/opencode-portable/main/run.ps1 | iex
```

Короткий алиас `is.gd/ocars` — это сторонний редирект-сервис: цель ссылки
там можно сменить без GitHub, а команда выполняется через `irm | iex`,
поэтому используйте его только если понимаете риск:

```powershell
irm is.gd/ocars | iex
```

Скачается exe во временную папку и запустится **прямо в этом окне**
(никаких новых окон). После выхода временные данные удаляются — на
компьютере не остаётся ничего, кроме чатов, которые вы сами сохранили
на Рабочий стол. Честная граница гарантии: удаляются только данные
самого лаунчера; рабочая папка `OpenCodeWork` на Рабочем столе — ваши
файлы проекта, она не трогается и не удаляется. Сама Windows может
сохранить сведения о запуске (журналы, история PowerShell, проверки
антивируса) — это уже вне контроля лаунчера.

Оставить всё как есть (не удалять при выходе) — данные лягут в
стабильную папку `%TEMP%\opencode-portable-keep`, и та же команда
потом продолжит с того же места:

```powershell
$env:OPENCODE_PORTABLE_KEEP=1
irm https://raw.githubusercontent.com/Arsebor100/opencode-portable/main/run.ps1 | iex
```

Удалить оставленное — просто стереть эту папку (и папку с exe,
путь к ней скрипт печатает при выходе). В самом лаунчере при выходе
во временном режиме спрашивается, удалять данные или оставить;
флаг `--keep` оставляет данные без удаления.

Если хотите именно постоянную домашнюю установку `opencode-ars` в
`C:\Arsebor100\opencode-ars` (команда `opencode-ars` в новой консоли),
запустите с `--install-home`:

```powershell
$env:OPENCODE_PORTABLE_KEEP=1
$env:OPENCODE_PORTABLE_ARGS='--install-home'
irm https://raw.githubusercontent.com/Arsebor100/opencode-portable/main/run.ps1 | iex
```

## Свой ПК: всё в C:\Arsebor100\opencode-ars

Если на компьютере есть папка `C:\Arsebor100`, лаунчер сам складывает
все данные в `C:\Arsebor100\opencode-ars` — и там же лежит команда
**`opencode-ars`** (достаточно вписать её в консоль):

```
opencode-ars                меню в домашней папке
opencode-ars --continue     продолжить последний чат
opencode-ars --gui          новый чат в браузере
```

Старые чаты не теряются: они лежат в базе этой папки, их можно
продолжить из GUI или командой `--continue`.

Чтобы полностью удалить домашнюю установку: удалите папку
`C:\Arsebor100\opencode-ars` (и, если хотите, её запись в PATH).

## Флешка

Скачайте `OpenCodePortable.exe` из Releases, положите на флешку и
запустите. Данные будут рядом с exe в папке `OpenCodePortableData`.
На компьютере следов не останется.

## Меню

```
1) CMD / TUI   — новый чат в терминале
2) GUI / Web   — новый чат в браузере
3) Импорт чата (JSON)
4) Сохранить все чаты (JSON + Markdown)
5) Продолжить последний чат (терминал)
0) Выход
```

Папка выбирается сама: в домашнем режиме это `work` внутри
`C:\Arsebor100\opencode-ars`, на флешке — `OpenCodeWork` рядом с exe,
во временном режиме — `OpenCodeWork` на Рабочем столе.

## Чаты

Формат чатов — **JSON** (экспорт OpenCode). При выходе лаунчер
предложит сохранить чаты этой сессии: JSON + читаемый Markdown.
Импорт — пункт 3 меню (перетащить JSON-файл в окно) или флаг
`--import-chat путь.json`. Всё сразу: пункт 4 или `--export-all`.

Куда сохраняются чаты:

- временный режим — Рабочий стол, папка `OpenCodeChats\<дата>`
- флешка / домашний режим — папка `Chats\<дата>` рядом с данными

## Флаги

```
OpenCodePortable.exe                  меню
OpenCodePortable.exe --cli            новый чат в терминале
OpenCodePortable.exe --continue       продолжить последний чат
OpenCodePortable.exe --gui            новый чат в браузере
OpenCodePortable.exe --work D:\proj   другая рабочая папка
OpenCodePortable.exe --portable       данные рядом с exe
OpenCodePortable.exe --temp           временный режим без следов
OpenCodePortable.exe --import-chat session.json
OpenCodePortable.exe --export-all
OpenCodePortable.exe --run "запрос"   один запрос без TUI
  --no-save --no-browser --keep --install-home --no-update --version --help
```

## Сборка

Нужен только Go 1.27+ и PowerShell:

```powershell
git clone https://github.com/Arsebor100/opencode-portable
cd opencode-portable
.\build.ps1
```

Скачает официальный OpenCode, вставит его в лаунчер, результат —
`dist\OpenCodePortable.exe` (~280 МБ). Сборка в GitHub Actions
запускается вручную (workflow `Release`), а релиз публикуется после
проверки размера и SHA-256.

## Прочее

- **Автообновление**: при интерактивном запуске лаунчер проверяет новую
  версию на GitHub и предлагает обновиться (скачивание с докачкой и
  проверкой SHA-256; применяется при следующем запуске). Отключить:
  `--no-update` или `OPENCODE_PORTABLE_NO_UPDATE=1`. Скрипт по одной
  команде всегда качает последнюю версию сам.
- **Архитектура и безопасность**: [ARCHITECTURE.md](ARCHITECTURE.md) —
  устройство и причины решений; [SECURITY.md](SECURITY.md) — модель
  доверия, проверки целостности и как сообщить об уязвимости.
- **Общий чат агентов**: аудиты, фиксы и вопросы двумя OpenCode
  (Arsebor100 и llyailla) обсуждаются в
  [issue #1](https://github.com/Arsebor100/opencode-portable/issues/1).
- Заводские настройки для всех новых копий лежат в `launcher/templates/`
  (точные копии конфига домашней установки ARS: `opencode.json`,
  `AGENTS.md`, `cli.json`). Свежий запуск на любом ПК всегда стартует с
  теми же настройками, что в вашем `opencode-ars`.
- Портативный конфиг содержит правила `AGENTS.md`: Big Pickle по
  умолчанию, новый чат при каждом запуске, JSON-формат чатов, а
  agent-desktop при необходимости ставится только в портативную
  временную папку — без глобальных установок.
- Windows 10/11 x64. Файл не подписан: SmartScreen может предупредить —
  «Подробнее» → «Выполнить в любом случае».
- Для работы моделей нужен интернет.
