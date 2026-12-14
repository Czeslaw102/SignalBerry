import bb.cascades 1.4

Page {
    id: page
    default property alias pageBody: body.controls
    property variant callBannerController: null

    content: Container {
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        layout: StackLayout { orientation: LayoutOrientation.TopToBottom }

        CallBanner { controller: page.callBannerController }

        Container {
            id: body
            horizontalAlignment: HorizontalAlignment.Fill
            verticalAlignment: VerticalAlignment.Fill
            layout: DockLayout {}
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
        }
    }
}
