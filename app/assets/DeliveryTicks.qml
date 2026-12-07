import bb.cascades 1.4
import "Presentation.js" as Format

ImageView {
    property variant colors: null
    property int stage
    property bool showReadReceipts
    property int displayedStage: stage === 3 && !showReadReceipts ? 2 : stage
    visible: displayedStage > 0
    verticalAlignment: VerticalAlignment.Center
    preferredWidth: ui.du(displayedStage > 1 ? 3.0 : 2.4)
    preferredHeight: ui.du(2.4)
    imageSource: displayedStage < 1 ? "" : displayedStage === 1
        ? "asset:///images/tick.png" : "asset:///images/ticks.png"
    filterColor: Color.create(colors ? (displayedStage === 3 ? colors.tickRead : colors.tick)
        : displayedStage === 3 ? "#7DC4FF" : "#BCCDE2")
    scalingMethod: ScalingMethod.AspectFit
    loadEffect: ImageViewLoadEffect.None
    accessibility.name: Format.deliveryLabel(displayedStage)
}
