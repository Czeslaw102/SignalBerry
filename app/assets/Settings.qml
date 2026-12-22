// Settings groups adapted from HyperBerry by Andrea Faggin (GPL-3.0).
import bb.cascades 1.4

CallPage {
    id: page
    property variant navigator
    property string settingsSection
    property bool canSave: navigator && navigator.settingsReady && !navigator.preferenceId
    property bool ready: false
    onCreationCompleted: ready = true

    function titleFor(section) {
        switch (section) {
        case "appearance": return qsTr("Wygląd")
        case "chats": return qsTr("Rozmowy")
        case "notifications": return qsTr("Powiadomienia")
        case "storage": return qsTr("Dane i pamięć")
        case "backup": return qsTr("Kopie zapasowe")
        case "about": return qsTr("O aplikacji")
        default: return qsTr("Ustawienia")
        }
    }
    function save(key, value) {
        if (ready && canSave) navigator.setPreference(key, value)
    }

    titleBar: TitleBar {
        title: page.titleFor(page.settingsSection)
        scrollBehavior: TitleBarScrollBehavior.Sticky
    }
    Container {
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        background: Color.create(appSettings.colors.page)
        ListView {
            visible: !page.settingsSection
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
            horizontalAlignment: HorizontalAlignment.Fill
            dataModel: ArrayDataModel { id: groups }
            listItemComponents: ListItemComponent {
                StandardListItem {
                    title: ListItemData.title
                    description: ListItemData.description
                }
            }
            onCreationCompleted: reload()
            onTriggered: {
                var section = groups.data(indexPath).section
                if (section === "account") page.navigator.openOwnProfile()
                else page.navigator.openSettings(section)
            }
            property bool linked: !!page.navigator && page.navigator.linked
            onLinkedChanged: reload()
            function reload() {
                groups.clear()
                if (page.settingsSection) return
                if (linked) groups.append({section:"account", title:qsTr("Konto"),
                    description:qsTr("Profil, synchronizacja, odłączenie urządzenia")})
                groups.append([
                    {section:"appearance", title:page.titleFor("appearance"), description:qsTr("Język, motyw, tekst i format czasu")},
                    {section:"chats", title:page.titleFor("chats"), description:qsTr("Klawisz Enter i otwieranie linków")},
                    {section:"notifications", title:page.titleFor("notifications"), description:qsTr("Podgląd, alerty, uruchamianie po restarcie")},
                    {section:"storage", title:page.titleFor("storage"), description:qsTr("Filmy, miniatury, pamięć podręczna i diagnostyka")}
                ])
            }
        }

        ControlDelegate {
            source: "BackupSettings.qml"
            visible: page.settingsSection === "backup"
            delegateActive: visible
            horizontalAlignment: HorizontalAlignment.Fill
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
            onControlChanged: if (control) control.navigator = page.navigator
        }

        ScrollView {
            visible: !!page.settingsSection && page.settingsSection !== "backup"
            horizontalAlignment: HorizontalAlignment.Fill
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
            Container {
                horizontalAlignment: HorizontalAlignment.Fill
                leftPadding: ui.du(2)
                rightPadding: ui.du(2)
                topPadding: ui.du(2)
                bottomPadding: ui.du(2)

                Container {
                    visible: page.settingsSection === "appearance"
                    horizontalAlignment: HorizontalAlignment.Fill
                    DropDown {
                        title: qsTr("Język aplikacji")
                        options: [
                            Option { text: "English"; value: "en"; selected: appSettings.language === "en" },
                            Option { text: "Polski"; value: "pl"; selected: appSettings.language === "pl" }
                        ]
                        onSelectedIndexChanged: if (page.ready && visible && selectedOption)
                            appSettings.language = selectedOption.value
                    }
                    Label {
                        visible: appSettings.language !== appSettings.activeLanguage
                        text: qsTr("Zamknij i uruchom ponownie SignalBerry, aby zmienić język.")
                        multiline: true
                        textStyle.fontSize: FontSize.PercentageValue
                        textStyle.fontSizeValue: appSettings.textScale
                    }
                    DropDown {
                        title: qsTr("Motyw")
                        options: [
                            Option { text: qsTr("Ciemny"); selected: appSettings.theme === 0 },
                            Option { text: qsTr("Jasny"); selected: appSettings.theme === 1 }
                        ]
                        onSelectedIndexChanged: if (page.ready && visible && selectedIndex >= 0) appSettings.theme = selectedIndex
                    }
                    DropDown {
                        visible: appSettings.theme === 0
                        title: qsTr("Ciemne tło")
                        options: [
                            Option { text: qsTr("Czarne"); selected: !appSettings.greyBackground },
                            Option { text: qsTr("Szare"); selected: appSettings.greyBackground }
                        ]
                        onSelectedIndexChanged: if (page.ready && selectedIndex >= 0) appSettings.greyBackground = selectedIndex === 1
                    }
                    DropDown {
                        title: qsTr("Rozmiar tekstu")
                        options: [
                            Option { text: qsTr("Mały"); value: 90; selected: appSettings.textScale === 90 },
                            Option { text: qsTr("Normalny"); value: 100; selected: appSettings.textScale === 100 },
                            Option { text: qsTr("Duży"); value: 120; selected: appSettings.textScale === 120 }
                        ]
                        onSelectedIndexChanged: if (page.ready && selectedOption) appSettings.textScale = selectedOption.value
                    }
                    DropDown {
                        title: qsTr("Interfejs")
                        options: [
                            Option { text: qsTr("Normalny"); selected: !appSettings.compact },
                            Option { text: qsTr("Kompaktowy"); selected: appSettings.compact }
                        ]
                        onSelectedIndexChanged: if (page.ready && selectedIndex >= 0) appSettings.compact = selectedIndex === 1
                    }
                    DropDown {
                        title: qsTr("Format czasu")
                        options: [
                            Option { text: qsTr("24 godziny"); selected: !appSettings.twelveHourClock },
                            Option { text: qsTr("12 godzin (AM/PM)"); selected: appSettings.twelveHourClock }
                        ]
                        onSelectedIndexChanged: if (page.ready && page.settingsSection === "appearance" && selectedIndex >= 0)
                            appSettings.twelveHourClock = selectedIndex === 1
                    }
                }

                Container {
                    visible: page.settingsSection === "chats"
                    horizontalAlignment: HorizontalAlignment.Fill
                    SettingsToggle {
                        title: qsTr("Enter wysyła wiadomość")
                        description: qsTr("Po wyłączeniu Enter dodaje nowy wiersz. Wiadomość wyślesz przyciskiem Wyślij.")
                        checked: appSettings.enterSends
                        onChanged: if (page.ready) appSettings.enterSends = value
                    }
                    LinkTargetPicker {
                        title: qsTr("Otwieraj zwykłe linki w")
                        available: page.ready && page.settingsSection === "chats"
                        preferredTarget: appSettings.webLinkTarget
                        apps: bridge.webApps
                        onTargetChosen: appSettings.webLinkTarget = target
                    }
                    LinkTargetPicker {
                        title: qsTr("Otwieraj linki YouTube w")
                        youtube: true
                        available: page.ready && page.settingsSection === "chats"
                        preferredTarget: appSettings.youtubeLinkTarget
                        apps: bridge.youtubeApps
                        onTargetChosen: appSettings.youtubeLinkTarget = target
                    }
                }

                Container {
                    visible: page.settingsSection === "notifications"
                    horizontalAlignment: HorizontalAlignment.Fill
                    SettingsToggle {
                        title: qsTr("Podgląd wiadomości")
                        description: qsTr("Pokaż treść w nowych powiadomieniach. Po wyłączeniu zobaczysz „Nowa wiadomość”.")
                        enabled: page.canSave
                        checked: !page.navigator || page.navigator.enginePrefs.preview
                        onChanged: if (page.settingsSection === "notifications") page.save("preview", value)
                    }
                    SettingsToggle {
                        title: qsTr("Alerty o wiadomościach")
                        description: qsTr("Steruje dźwiękiem i banerem. Rozmowy pozostają w zakładce SignalBerry w Hubie.")
                        enabled: page.canSave
                        checked: !page.navigator || page.navigator.enginePrefs.alerts
                        onChanged: if (page.settingsSection === "notifications") page.save("alerts", value)
                    }
                    SettingsToggle {
                        title: qsTr("Uruchamiaj po restarcie")
                        description: qsTr("BlackBerry 10 spróbuje uruchomić usługę w tle co 6 minut.")
                        enabled: !appSettings.bootBusy
                        checked: appSettings.startAtBoot
                        onChanged: if (page.ready) appSettings.startAtBoot = value
                    }
                    Label {
                        visible: !!text
                        text: appSettings.bootError
                        multiline: true
                        textStyle.color: Color.create(appSettings.colors.warning)
                    }
                }

                Container {
                    id: storageSettings
                    visible: page.settingsSection === "storage"
                    horizontalAlignment: HorizontalAlignment.Fill
                    property real attachmentLimit: page.navigator ? Number(page.navigator.session.attachmentLimit || 0) : 0
                    DropDown {
                        title: qsTr("Wysyłanie filmów")
                        options: [
                            Option { text: qsTr("Pytaj za każdym razem"); value: "ask"; selected: appSettings.videoCompression === "ask" },
                            Option { text: qsTr("Zawsze kompresuj"); value: "compress"; selected: appSettings.videoCompression === "compress" },
                            Option { text: qsTr("Zawsze wysyłaj oryginał"); value: "original"; selected: appSettings.videoCompression === "original" }
                        ]
                        onSelectedIndexChanged: if (page.ready && page.settingsSection === "storage" && selectedOption)
                            appSettings.videoCompression = selectedOption.value
                    }
                    Label {
                        multiline: true
                        textStyle.color: Color.create(appSettings.colors.muted)
                        text: appSettings.videoCompression === "original"
                            ? (storageSettings.attachmentLimit > 0
                                ? qsTr("Pomija kompresję. Limit Signala to około %1 MiB na plik.").arg((storageSettings.attachmentLimit / 1048576).toFixed(1))
                                : qsTr("Pomija kompresję. Obowiązuje limit pliku Signala."))
                            : appSettings.videoCompression === "compress"
                            ? qsTr("Kompresja filmu może potrwać kilka minut.")
                            : qsTr("Wybierz kompresję lub oryginał przed wysłaniem filmu.")
                    }
                    DropDown {
                        visible: appSettings.videoCompression !== "original"
                        title: qsTr("Jakość wysyłanych filmów")
                        options: [
                            Option { text: qsTr("Standardowa"); value: "standard"; selected: appSettings.videoQuality === "standard" },
                            Option { text: qsTr("Wysoka"); value: "high"; selected: appSettings.videoQuality === "high" }
                        ]
                        onSelectedIndexChanged: if (page.ready && page.settingsSection === "storage" && selectedOption)
                            appSettings.videoQuality = selectedOption.value
                    }
                    SettingsToggle {
                        title: qsTr("Zbieraj logi diagnostyczne")
                        description: qsTr("Zapisuj logi interfejsu i usługi działającej w tle.")
                        checked: appSettings.collectLogs
                        onChanged: if (page.ready && page.settingsSection === "storage") appSettings.collectLogs = value
                    }
                    SettingsToggle {
                        title: qsTr("Automatycznie wczytuj miniatury")
                        description: qsTr("Wczytuje podgląd zdjęć i filmów w otwartej rozmowie. Dotknięcie załącznika otwiera go na żądanie.")
                        enabled: page.canSave
                        checked: !page.navigator || page.navigator.enginePrefs.autoPhoto
                        onChanged: if (page.settingsSection === "storage") page.save("autoPhoto", value)
                    }
                    SettingsToggle {
                        title: qsTr("Wczytuj miniatury przez sieć komórkową")
                        description: qsTr("Większe filmy pobierają się automatycznie tylko przez Wi-Fi. Dotknięcie załącznika pobiera go w każdej sieci.")
                        enabled: page.canSave && page.navigator.enginePrefs.autoPhoto
                        checked: !page.navigator || page.navigator.enginePrefs.photoOnMobile
                        onChanged: if (page.settingsSection === "storage") page.save("photoOnMobile", value)
                    }
                    DropDown {
                        id: cacheLimit
                        property int limit: page.navigator ? page.navigator.enginePrefs.cacheMiB : 64
                        title: qsTr("Limit pamięci podręcznej multimediów")
                        enabled: page.canSave && !page.navigator.cacheId
                        options: [
                            Option { text: "64 MiB"; value: 64; selected: cacheLimit.limit === 64 },
                            Option { text: "128 MiB"; value: 128; selected: cacheLimit.limit === 128 },
                            Option { text: "256 MiB"; value: 256; selected: cacheLimit.limit === 256 },
                            Option { text: "512 MiB"; value: 512; selected: cacheLimit.limit === 512 }
                        ]
                        onSelectedIndexChanged: if (page.settingsSection === "storage" && selectedOption)
                            page.save("cacheMiB", selectedOption.value)
                    }
                    Label {
                        visible: page.navigator && page.navigator.cacheBytes >= 0
                        text: qsTr("Pamięć podręczna multimediów: %1 MiB")
                            .arg(page.navigator ? (page.navigator.cacheBytes / 1048576).toFixed(1) : "")
                        textStyle.color: Color.create(appSettings.colors.muted)
                    }
                    Button {
                        horizontalAlignment: HorizontalAlignment.Fill
                        text: qsTr("Wyczyść pamięć podręczną multimediów")
                        enabled: !!page.navigator && !page.navigator.cacheId
                        onClicked: page.navigator.refreshCache(true)
                    }
                }

                Container {
                    visible: page.settingsSection === "about"
                    horizontalAlignment: HorizontalAlignment.Fill
                    ImageView {
                        horizontalAlignment: HorizontalAlignment.Center
                        preferredWidth: ui.du(16)
                        preferredHeight: ui.du(16)
                        scalingMethod: ScalingMethod.AspectFit
                        imageSource: "asset:///images/icon-144.png"
                    }
                    Label {
                        horizontalAlignment: HorizontalAlignment.Center
                        text: qsTr("SignalBerry %1").arg(appSettings.version)
                        textStyle.fontWeight: FontWeight.W600
                    }
                    Label {
                        horizontalAlignment: HorizontalAlignment.Center
                        text: qsTr("Klient Signal dla BlackBerry 10")
                    }
                    Label {
                        horizontalAlignment: HorizontalAlignment.Center
                        multiline: true
                        text: qsTr("Interfejs na podstawie HyperBerry, kod Signal z mautrix-signal.")
                        textStyle.textAlign: TextAlign.Center
                        textStyle.color: Color.create(appSettings.colors.muted)
                    }
                }
            }
        }
    }
}
