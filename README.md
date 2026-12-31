# Spotify Life

Пускает через прокси только Spotify. Остальные программы и сайты на компьютере работают как раньше, напрямую. Windows, macOS, Linux.

[English below](#english)

> [!WARNING]
> **Spotify не разрешает VPN и прокси.** Поддержка Spotify ответила, что они могут привести к ограничениям, а [правила](https://www.spotify.com/us/legal/user-guidelines/) запрещают обходить территориальные ограничения. Подписку, которой пользуются не в стране её оформления, могут отменить без возврата денег. Программа от этого не защищает. Используйте на свой риск.

## Зачем

- Spotify принимает прокси с логином и паролем, но часто падает с ошибкой входа.
- Кнопка «Войти» открывает обычный браузер, и вход идёт мимо прокси.
- Часть соединений приложение открывает мимо собственной настройки прокси.

Spotify Life решает все три проблемы. Она живёт в фоне, сама вводит пароль от прокси и показывает состояние значком: в трее Windows, в строке меню macOS, в панели Linux.

| Значок | Что значит |
|---|---|
| зелёный, пульс | вход и приложение идут через прокси |
| жёлтый, пульс | прокси работает, но подключено не всё |
| красный, ровная линия | прокси не работает |
| серый, ровная линия | прокси не задан или ещё проверяется |

В меню значка написано, какую страну видит сам Spotify.

## Установка

**Windows:** скачай и запусти [Spotify-Life-Setup.exe](https://github.com/scp-oss/spotify-life/releases/latest/download/Spotify-Life-Setup.exe). Права администратора для установки не нужны. Появятся ярлыки на рабочем столе и в меню «Пуск», программа будет в списке установленных приложений.

Windows, в PowerShell (то же самое, с проверкой контрольной суммы):

```powershell
irm https://raw.githubusercontent.com/scp-oss/spotify-life/main/install.ps1 | iex
```

macOS 13 и новее, Linux:

```sh
curl -fsSL https://raw.githubusercontent.com/scp-oss/spotify-life/main/install.sh | sh
```

Откроется страница настройки:

1. **Прокси.** Вставь строку от продавца: `логин:пароль@адрес:порт`. Подойдёт HTTP или SOCKS5. Неработающий прокси не сохранится.
2. **Вход через прокси.** Нажми «Включить» и подтверди права администратора. Кнопка «Войти» в Spotify по-прежнему открывает твой обычный браузер, но страницы входа Spotify в нём идут через прокси. Браузер по умолчанию программа не меняет.
3. **Приложение Spotify.** Нажми «Подключить Spotify», оно перезапустится. Теперь кнопка «Войти» в Spotify работает через прокси.

## Браузер Spotify

В меню значка есть «Браузер Spotify»: отдельное окно со своим профилем, в котором через прокси идут все сайты. Обычный браузер остаётся как был.

- **Вход по ссылке.** Нажми «Войти» в приложении Spotify, скопируй адрес из открывшегося браузера и вставь его в это окно. После входа приложение получит ответ само.
- **Веб-плеер.** Кнопка «Веб-плеер» открывает open.spotify.com.

Пункт 2 для этого не нужен, права администратора тоже. Окно работает на Chrome, Edge, Brave или другом Chromium, который уже есть на компьютере.

Нет ни одного браузера? Программа предложит скачать Chrome for Testing с сайта Google, около 220 МБ. Для входа его хватит, а веб-плееру может понадобиться обычный Chrome или Edge. Он лежит в папке программы, удаляется вместе с ней и открывает ссылки, только пока в Windows нет другого браузера.

## Как это устроено

- Приложение Spotify настраивается на `127.0.0.1:18425`. Оттуда соединения уходят на твой прокси уже с паролем.
- Пункт 2 добавляет в файл `hosts` адреса входа и служебного канала Spotify, они начинают вести на этот же компьютер, порт 443. Программа читает только имя сайта и передаёт зашифрованные данные дальше через прокси. Расшифровать их она не может. Соединения с чужими именами она отклоняет.
- Начало запроса к прокси уходит двумя частями: некоторые провайдеры обрывают соединение, если видят его целиком.
- Если Spotify переустановили и его настройка прокси стёрлась, программа вернёт её сама. Если фоновая часть упала, в Windows она запустится снова и запишет причину в журнал.
- Страница настройки доступна только с этого компьютера и защищена случайным ключом.

Пароль от прокси хранится только у тебя: в Windows зашифрован для твоей учётной записи, в macOS и Linux лежит в файле, который может читать только твой пользователь.

## Ограничения

- Пока программа выключена, Spotify остаётся без сети и не идёт напрямую.
- Веб-плеер open.spotify.com работает через прокси только в «Браузере Spotify».
- Расширение браузера со своим прокси может увести страницу входа мимо пункта 2.
- Приложение может открыть напрямую соединение с адресом, которого ещё нет в списке. Нашёл такое, создай issue.
- В GNOME для значка нужно расширение AppIndicator.
- Программа не подписана, поэтому Windows может показать предупреждение SmartScreen.

## Удаление

Windows: «Параметры» → «Приложения» → Spotify Life → «Удалить».

```sh
# macOS
"$HOME/Library/Application Support/SpotifyLife/spotify-life" uninstall
# Linux
~/.local/share/spotify-life/spotify-life uninstall
```

Вернутся прежние настройки Spotify и файл `hosts`.

## Сборка

Нужен Go 1.24 или новее: `sh build.sh 0.2.0`. Версии для macOS собираются на Mac.

---

## English

> [!WARNING]
> **Spotify does not allow VPNs or proxies.** Spotify support says they can lead to restrictions, and the [user guidelines](https://www.spotify.com/us/legal/user-guidelines/) forbid circumventing territorial restrictions. A subscription used outside its country can be cancelled without a refund. This program does not protect you from that. Use it at your own risk.

Sends only Spotify through a proxy. Every other program and site keeps its own connection. Windows, macOS, Linux.

The Spotify app takes a proxy with a password but often fails to log in with it, its Log in button opens your ordinary browser past the proxy, and some of its connections ignore the proxy setting. Spotify Life runs in the background, adds the proxy password itself, covers login and those connections, and shows the state as an icon in the tray, menu bar or panel.

Install on Windows with [Spotify-Life-Setup.exe](https://github.com/scp-oss/spotify-life/releases/latest/download/Spotify-Life-Setup.exe) or `irm https://raw.githubusercontent.com/scp-oss/spotify-life/main/install.ps1 | iex`, on macOS 13+ and Linux with `curl -fsSL https://raw.githubusercontent.com/scp-oss/spotify-life/main/install.sh | sh`. Then follow the three steps on the page that opens. Step 2 asks for administrator rights, because it adds Spotify login addresses to the hosts file. Your default browser is not changed.

**Spotify browser** in the icon's menu is a separate window where every site goes through the proxy. Press Log in in the Spotify app, copy the address from the browser that opens and paste it there; the app gets the answer by itself. The web player works there too. It needs neither step 2 nor administrator rights.

If the computer has no browser at all, the program offers to download Chrome for Testing from Google into its own folder. Remove everything from Windows Settings → Apps, or with `spotify-life uninstall`.

TLS is never decrypted: the program reads only the server name and passes the bytes on.

---

Проект не связан со Spotify AB. Not affiliated with Spotify AB. MIT license.
