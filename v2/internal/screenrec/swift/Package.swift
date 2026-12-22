// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "Screenrec",
    platforms: [.macOS(.v13)],
    products: [.library(name: "Screenrec", type: .dynamic, targets: ["Screenrec"])],
    dependencies: [],
    targets: [
        .target(name: "Screenrec"),
    ],
    swiftLanguageModes: [.v5]
)
