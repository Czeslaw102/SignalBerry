import bb.cascades 1.4
import "Presentation.js" as Format

Container {
    id: row
    property variant entry: ({})
    property variant appearance
    property string owner
    horizontalAlignment: HorizontalAlignment.Fill
    leftPadding: ui.du(2)
    rightPadding: ui.du(2)
    topPadding: ui.du(0.6)
    bottomPadding: ui.du(0.6)

    function name(peer, label) {
        if (peer && peer === owner) return qsTr("Ty")
        return label || peer || qsTr("Nieznany członek grupy")
    }

    function notice(event) {
        if (!event) return ""
        var actor = name(event.actor, event.actorName)
        var target = name(event.target, event.targetName)
        switch (event.kind) {
        case "created": return qsTr("Grupa utworzona przez %1.").arg(actor)
        case "added": return qsTr("%1 dodaje do grupy: %2.").arg(actor).arg(target)
        case "joined": return qsTr("%1 dołącza do grupy.").arg(target)
        case "removed": return qsTr("%1 usuwa z grupy: %2.").arg(actor).arg(target)
        case "left": return qsTr("%1 opuszcza grupę.").arg(target)
        case "invited": return qsTr("%1 zaprasza do grupy: %2.").arg(actor).arg(target)
        case "revoked": return qsTr("%1 cofa zaproszenie dla %2.").arg(actor).arg(target)
        case "declined": return qsTr("%1 odrzuca zaproszenie do grupy.").arg(target)
        case "requested": return qsTr("%1 prosi o dołączenie do grupy.").arg(target)
        case "requestDenied": return qsTr("%1 odrzuca prośbę o dołączenie od %2.").arg(actor).arg(target)
        case "requestWithdrawn": return qsTr("%1 wycofuje prośbę o dołączenie.").arg(target)
        case "approved": return qsTr("%1 zatwierdza dołączenie do grupy: %2.").arg(actor).arg(target)
        case "admin": return qsTr("%1 nadaje uprawnienia administratora: %2.").arg(actor).arg(target)
        case "member": return qsTr("%1 odbiera uprawnienia administratora: %2.").arg(actor).arg(target)
        case "title": return qsTr("%1 zmienia nazwę grupy na „%2”.").arg(actor).arg(event.text || "")
        case "avatar": return qsTr("%1 zmienia zdjęcie grupy.").arg(actor)
        case "avatarRemoved": return qsTr("%1 usuwa zdjęcie grupy.").arg(actor)
        case "description": return qsTr("%1 zmienia opis grupy.").arg(actor)
        case "timer": return qsTr("%1 zmienia ustawienia znikających wiadomości.").arg(actor)
        case "permissions": return qsTr("%1 zmienia uprawnienia grupy.").arg(actor)
        case "inviteLink": return qsTr("%1 zmienia link z zaproszeniem do grupy.").arg(actor)
        case "terminated": return qsTr("%1 zamyka grupę.").arg(actor)
        default: return qsTr("Zaktualizowano grupę.")
        }
    }

    Label {
        horizontalAlignment: HorizontalAlignment.Fill
        multiline: true
        textFormat: TextFormat.Plain
        text: row.notice(row.entry.groupEvent) +
            (row.entry.timeAt ? " · " + Format.clock(row.entry.timeAt, row.appearance && row.appearance.twelveHourClock) : "")
        textStyle.textAlign: TextAlign.Center
        textStyle.fontSize: FontSize.PercentageValue
        textStyle.fontSizeValue: row.appearance ? 0.85 * row.appearance.textScale : 85
        textStyle.color: Color.create(row.appearance ? row.appearance.colors.muted : "#AEBBCF")
    }
}
