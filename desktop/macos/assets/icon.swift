// Build the Finder icon from a branching trace, at each native pixel size.
// Uses Core Graphics without a display or third-party image tooling.
import CoreGraphics
import Foundation
import ImageIO
import UniformTypeIdentifiers

let directory = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
for points in [16, 32, 128, 256, 512] {
    for density in [1, 2] {
        let pixels = points * density
        let scale = CGFloat(pixels) / 100
        let context = CGContext(data: nil, width: pixels, height: pixels, bitsPerComponent: 8,
                                bytesPerRow: 0, space: CGColorSpaceCreateDeviceRGB(),
                                bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
        context.scaleBy(x: scale, y: scale)
        let teal = CGColor(red: 0.08, green: 0.19, blue: 0.20, alpha: 1)
        let mint = CGColor(red: 0.66, green: 0.96, blue: 0.84, alpha: 1)
        context.setFillColor(teal)
        context.addPath(CGPath(roundedRect: CGRect(x: 7, y: 7, width: 86, height: 86),
                               cornerWidth: 20, cornerHeight: 20, transform: nil))
        context.fillPath()

        context.setStrokeColor(mint)
        context.setLineWidth(6)
        context.move(to: CGPoint(x: 34, y: 30))
        context.addLine(to: CGPoint(x: 34, y: 70))
        context.move(to: CGPoint(x: 34, y: 30))
        context.addCurve(to: CGPoint(x: 67, y: 64), control1: CGPoint(x: 34, y: 58),
                         control2: CGPoint(x: 67, y: 40))
        context.strokePath()
        for (x, y) in [(34, 30), (34, 70), (67, 64)] {
            let center = CGPoint(x: x, y: y)
            context.setFillColor(mint)
            context.fillEllipse(in: CGRect(origin: center, size: .zero).insetBy(dx: -10, dy: -10))
            if y != 64 {
                context.setFillColor(teal)
                context.fillEllipse(in: CGRect(origin: center, size: .zero).insetBy(dx: -4, dy: -4))
            }
        }
        let suffix = density == 2 ? "@2x" : ""
        let filename = "icon_\(points)x\(points)\(suffix).png"
        let output = directory.appendingPathComponent(filename) as CFURL
        let file = CGImageDestinationCreateWithURL(output, UTType.png.identifier as CFString, 1, nil)!
        CGImageDestinationAddImage(file, context.makeImage()!, nil)
        precondition(CGImageDestinationFinalize(file))
    }
}
