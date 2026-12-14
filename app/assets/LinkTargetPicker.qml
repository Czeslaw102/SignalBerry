import bb.cascades 1.4

DropDown {
    id: picker
    horizontalAlignment: HorizontalAlignment.Fill
    property bool available: false
    property bool youtube: false
    property string preferredTarget
    property variant apps: []
    property bool populating: false
    signal targetChosen(string target)
    attachedObjects: ComponentDefinition { id: appOption; Option {} }

    function addApp(label, target) {
        var option = appOption.createObject()
        if (!option) return
        option.text = label
        option.value = target
        option.selected = target === preferredTarget
        add(option)
    }

    function reload() {
        populating = true
        removeAll()
        if (youtube) addApp(qsTr("Tube (gdy jest dostępny)"), "")
        addApp(qsTr("Przeglądarka BlackBerry"), "sys.browser")
        for (var i = 0; i < apps.length; ++i)
            addApp(apps[i].label, apps[i].target)
        if (selectedIndex < 0 && preferredTarget)
            addApp(qsTr("Wybrana aplikacja (niedostępna)"), preferredTarget)
        populating = false
    }

    onAvailableChanged: if (available) {
        reload()
        bridge.refreshLinkApps(youtube)
    }
    onAppsChanged: if (available) reload()
    onSelectedIndexChanged: if (available && !populating && selectedOption)
        targetChosen(selectedOption.value)
}
