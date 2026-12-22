import bb.cascades 1.4

// The Passport uses a compact cover when more applications are open.
MultiCover {
    id: cover
    property variant counts: ({})
    property bool linked: false
    ActiveFrame {
        MultiCover.level: CoverDetailLevel.High
        counts: cover.counts
        linked: cover.linked
    }
    SceneCover {
        MultiCover.level: CoverDetailLevel.Medium
        content: ActiveFrameContent {
            compact: true
            counts: cover.counts
            linked: cover.linked
        }
    }
}
