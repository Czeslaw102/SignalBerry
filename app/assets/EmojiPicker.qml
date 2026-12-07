// Grid and keyboard navigation adapted from HyperBerry by Andrea Faggin (GPL-3.0).
import bb.cascades 1.4

Container {
    id: picker
    signal picked(string emoji)
    property bool modelActive: false
    property real availableWidth: 0
    property int columns: availableWidth >= ui.px(1200) ? 14 : 9
    property variant cells: []
    horizontalAlignment: HorizontalAlignment.Fill
    background: Color.create(appSettings.colors.panel)

    function select(group) {
        grid.scrollToItem([group], ScrollAnimation.None)
        mark(group)
    }

    function mark(group) {
        for (var i = 0; i < cells.length; ++i)
            cells[i].marked = i === group
    }

    onCreationCompleted: {
        var groups = emojis.groups()
        var buttons = []
        for (var i = 0; i < groups.length; ++i) {
            var button = category.createObject()
            button.group = i
            button.iconImage = groups[i].image
            button.title = groups[i].title
            button.selected.connect(picker.select)
            strip.add(button)
            buttons.push(button)
        }
        cells = buttons
        mark(0)
    }

    attachedObjects: [
        LayoutUpdateHandler {
            onLayoutFrameChanged: picker.availableWidth = layoutFrame.width
        },
        ComponentDefinition {
            id: category
            Container {
                id: cell
                property int group: 0
                property alias iconImage: icon.image
                property string title
                property bool marked: false
                signal selected(int group)
                preferredHeight: ui.du(7.8)
                layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                layout: DockLayout {}
                focusPolicy: FocusPolicy.Key
                accessibility.name: title
                background: focused ? Color.create(appSettings.colors.focus) : Color.Transparent

                gestureHandlers: TapHandler { onTapped: cell.selected(cell.group) }
                keyListeners: KeyListener {
                    onKeyReleased: {
                        if (event.key === 13 || event.key === 10 || event.keycap === 0xf00d)
                            cell.selected(cell.group)
                    }
                }
                ImageView {
                    id: icon
                    preferredWidth: ui.du(5.8)
                    preferredHeight: ui.du(5.8)
                    horizontalAlignment: HorizontalAlignment.Center
                    verticalAlignment: VerticalAlignment.Center
                    scalingMethod: ScalingMethod.AspectFit
                    loadEffect: ImageViewLoadEffect.None
                }
                Container {
                    visible: cell.marked
                    horizontalAlignment: HorizontalAlignment.Fill
                    verticalAlignment: VerticalAlignment.Bottom
                    preferredHeight: ui.du(0.45)
                    background: Color.create("#5295F8")
                }
            }
        }
    ]

    Container {
        id: strip
        horizontalAlignment: HorizontalAlignment.Fill
        layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
    }

    ListView {
        id: grid
        property variant appearance: appSettings
        horizontalAlignment: HorizontalAlignment.Fill
        preferredHeight: picker.availableWidth > 0
            ? Math.floor(3 * picker.availableWidth / picker.columns) : ui.du(25)
        dataModel: picker.modelActive ? emojis : null
        layout: GridListLayout {
            columnCount: picker.columns
            cellAspectRatio: 1.0
            headerMode: ListHeaderMode.Standard
        }
        attachedObjects: ListScrollStateHandler {
            onFirstVisibleItemChanged: if (picker.modelActive && firstVisibleItem.length) picker.mark(firstVisibleItem[0])
        }

        listItemComponents: [
            ListItemComponent {
                type: "header"
                Header { title: ListItemData }
            },
            ListItemComponent {
                type: "item"
                Container {
                    id: tile
                    horizontalAlignment: HorizontalAlignment.Fill
                    verticalAlignment: VerticalAlignment.Fill
                    layout: DockLayout {}
                    accessibility.name: ListItemData.emoji || ""
                    property variant palette: tile.ListItem.view ? tile.ListItem.view.appearance.colors : null
                    background: (tile.ListItem.active || tile.ListItem.selected) && tile.palette
                        ? Color.create(tile.palette.focus) : Color.Transparent
                    ImageView {
                        horizontalAlignment: HorizontalAlignment.Center
                        verticalAlignment: VerticalAlignment.Center
                        preferredWidth: ui.du(6)
                        preferredHeight: ui.du(6)
                        image: ListItemData.image
                        scalingMethod: ScalingMethod.AspectFit
                        loadEffect: ImageViewLoadEffect.None
                    }
                }
            }
        ]

        onTriggered: {
            if (dataModel && indexPath.length === 2) {
                var item = dataModel.data(indexPath)
                if (item && item.emoji) picker.picked(item.emoji)
            }
        }
    }
}
