import bb.cascades 1.4

SceneCover {
    property alias counts: frame.counts
    property alias linked: frame.linked
    content: ActiveFrameContent { id: frame }
}
