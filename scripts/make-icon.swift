import AppKit

let output = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
try FileManager.default.createDirectory(at: output, withIntermediateDirectories: true)

func rounded(_ rect: NSRect, _ radius: CGFloat, _ color: NSColor) {
    color.setFill()
    NSBezierPath(roundedRect: rect, xRadius: radius, yRadius: radius).fill()
}

for size in [16, 32, 64, 128, 256, 512, 1024] {
    let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: size, pixelsHigh: size,
        bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
        colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: bitmap)
    let transform = AffineTransform(scale: CGFloat(size) / 1024)
    (transform as NSAffineTransform).concat()
    let plate = NSBezierPath(roundedRect: NSRect(x: 32, y: 32, width: 960, height: 960), xRadius: 212, yRadius: 212)
    NSGradient(starting: NSColor(srgbRed: 0.06, green: 0.19, blue: 0.24, alpha: 1),
               ending: NSColor(srgbRed: 0.12, green: 0.36, blue: 0.39, alpha: 1))!.draw(in: plate, angle: 55)
    let phone = NSBezierPath(roundedRect: NSRect(x: 310, y: 212, width: 380, height: 626), xRadius: 74, yRadius: 74)
    NSColor(srgbRed: 0.63, green: 0.97, blue: 0.84, alpha: 1).setStroke()
    phone.lineWidth = 30
    phone.stroke()
    rounded(NSRect(x: 425, y: 769, width: 150, height: 16), 8, NSColor.white.withAlphaComponent(0.9))
    rounded(NSRect(x: 250, y: 235, width: 485, height: 275), 40, NSColor(srgbRed: 0.35, green: 0.81, blue: 0.75, alpha: 1))
    rounded(NSRect(x: 250, y: 456, width: 205, height: 104), 30, NSColor(srgbRed: 0.35, green: 0.81, blue: 0.75, alpha: 1))
    rounded(NSRect(x: 265, y: 208, width: 510, height: 278), 38, NSColor(srgbRed: 0.89, green: 0.99, blue: 0.94, alpha: 1))
    let arrow = NSBezierPath()
    arrow.move(to: NSPoint(x: 401, y: 348))
    arrow.line(to: NSPoint(x: 631, y: 348))
    arrow.move(to: NSPoint(x: 567, y: 412))
    arrow.line(to: NSPoint(x: 631, y: 348))
    arrow.line(to: NSPoint(x: 567, y: 284))
    arrow.lineWidth = 26
    arrow.lineCapStyle = .round
    arrow.lineJoinStyle = .round
    NSColor(srgbRed: 0.07, green: 0.31, blue: 0.32, alpha: 1).setStroke()
    arrow.stroke()
    NSGraphicsContext.restoreGraphicsState()
    let png = bitmap.representation(using: .png, properties: [:])!
    if size <= 512 { try png.write(to: output.appendingPathComponent("icon_\(size)x\(size).png")) }
    if size >= 32 { try png.write(to: output.appendingPathComponent("icon_\(size / 2)x\(size / 2)@2x.png")) }
}
