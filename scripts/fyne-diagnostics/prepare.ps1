param(
    [string]$OutputDirectory = (Join-Path $PSScriptRoot "..\..\bin\fyne-diagnostics")
)

$ErrorActionPreference = "Stop"
$projectDirectory = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot "..\.."))
$outputPath = [IO.Path]::GetFullPath($OutputDirectory)
$utf8 = New-Object System.Text.UTF8Encoding($false)

function Replace-Once([string]$Source, [string]$Before, [string]$After, [string]$Name) {
    $count = [regex]::Matches($Source, [regex]::Escape($Before)).Count
    if ($count -ne 1) {
        throw "Fyne diagnostics patch '$Name' expected one anchor; found $count. Review the toolkit changes before building."
    }
    return $Source.Replace($Before, $After)
}

Push-Location $projectDirectory
try {
    $moduleJSON = & go list -m -json fyne.io/fyne/v2
    if ($LASTEXITCODE -ne 0) { throw "Cannot resolve the Fyne module." }
    $module = ($moduleJSON -join "`n") | ConvertFrom-Json
    if ($module.Version -ne "v2.6.3" -or $module.Replace) {
        throw "The diagnostics renderer overlay supports unmodified fyne.io/fyne/v2 v2.6.3 only. Review the overlay for this module version/replacement."
    }
    # Go 1.26 rejects overlays directly below GOMODCACHE. Use a directory alias
    # and a disposable modfile; all actual source writes stay in $outputPath.
    [IO.Directory]::CreateDirectory($outputPath) | Out-Null
    $moduleAlias = Join-Path $outputPath "fyne"
    if (Test-Path -LiteralPath $moduleAlias) {
        $aliasItem = Get-Item -LiteralPath $moduleAlias
        if ($aliasItem.LinkType -ne "Junction" -or
            [IO.Path]::GetFullPath([string]$aliasItem.Target) -ne [IO.Path]::GetFullPath($module.Dir)) {
            throw "The existing Fyne alias is not the expected directory junction: $moduleAlias"
        }
    } else {
        New-Item -ItemType Junction -Path $moduleAlias -Target $module.Dir | Out-Null
    }
    $modfilePath = Join-Path $outputPath "diagnostics.mod"
    [IO.File]::WriteAllText($modfilePath, [IO.File]::ReadAllText((Join-Path $projectDirectory "go.mod")), $utf8)
    [IO.File]::WriteAllText((Join-Path $outputPath "diagnostics.sum"), [IO.File]::ReadAllText((Join-Path $projectDirectory "go.sum")), $utf8)
    & go mod edit "-modfile=$modfilePath" "-replace=fyne.io/fyne/v2=$moduleAlias"
    if ($LASTEXITCODE -ne 0) { throw "Cannot prepare the diagnostics modfile." }

    $driverPath = Join-Path $moduleAlias "internal\driver\glfw"
    $loopPath = Join-Path $driverPath "loop.go"
    $windowPath = Join-Path $driverPath "window.go"
    $loopSource = [IO.File]::ReadAllText($loopPath).Replace("`r`n", "`n")
    $windowSource = [IO.File]::ReadAllText($windowPath).Replace("`r`n", "`n")

    $loopSource = Replace-Once $loopSource `
        "func (d *gLDriver) repaintWindow(w *window) bool {`n" `
        ("func (d *gLDriver) repaintWindow(w *window) bool {`n" +
         "`t// Snapshot the revision-specific callback before any rendering begins.`n" +
         "`tonFrameDraw := timerDiagnosticsFrameCallback(w)`n" +
         "`tvar drawStarted time.Time`n" +
         "`tif onFrameDraw != nil {`n`t`tdrawStarted = time.Now()`n`t}`n") `
        "draw start"
    $loopSource = Replace-Once $loopSource `
        "`tif view != nil && visible {`n`t`tview.SwapBuffers()`n`t}" `
        ("`tif view != nil && visible {`n`t`tview.SwapBuffers()`n" +
         "`t`tif onFrameDraw != nil {`n`t`t`tonFrameDraw(drawStarted, time.Now())`n`t`t}`n`t}") `
        "visible buffer submission"
    $windowSource = Replace-Once $windowSource `
        "func (w *window) destroy(d *gLDriver) {`n" `
        ("func (w *window) destroy(d *gLDriver) {`n" +
         "`ttimerDiagnosticsFrameCallbacks.Delete(w)`n") `
        "window callback cleanup"
    $windowSource = Replace-Once $windowSource `
        ("`tif w.mouseButton != 0 && w.mouseButton != desktop.MouseButtonSecondary && !w.mouseDragStarted {`n" +
         "`t`tobj, pos, _ := w.findObjectAtPositionMatching(w.canvas, previousPos, func(object fyne.CanvasObject) bool {`n" +
         "`t`t`t_, ok := object.(fyne.Draggable)`n" +
         "`t`t`treturn ok`n" +
         "`t`t})`n`n" +
         "`t`tdeltaX := mousePos.X - mouseDragPos.X`n" +
         "`t`tdeltaY := mousePos.Y - mouseDragPos.Y`n" +
         "`t`toverThreshold := math.Abs(float64(deltaX)) >= dragMoveThreshold || math.Abs(float64(deltaY)) >= dragMoveThreshold`n`n" +
         "`t`tif wid, ok := obj.(fyne.Draggable); ok && overThreshold {`n" +
         "`t`t`tw.mouseDragged = wid`n" +
         "`t`t`tw.mouseDraggedOffset = previousPos.Subtract(pos)`n" +
         "`t`t`tw.mouseDraggedObjStart = obj.Position()`n" +
         "`t`t`tw.mouseDragStarted = true`n" +
         "`t`t}`n" +
         "`t}") `
        ("`tif w.mouseButton != 0 && w.mouseButton != desktop.MouseButtonSecondary && !w.mouseDragStarted {`n" +
         "`t`tdragOrigin := mouseDragPos`n" +
         "`t`tif dragOrigin.IsZero() {`n" +
         "`t`t`tdragOrigin = previousPos`n" +
         "`t`t}`n" +
         "`t`tobj, pos, _ := w.findObjectAtPositionMatching(w.canvas, dragOrigin, func(object fyne.CanvasObject) bool {`n" +
         "`t`t`t_, ok := object.(fyne.Draggable)`n" +
         "`t`t`treturn ok`n" +
         "`t`t})`n`n" +
         "`t`tdeltaX := mousePos.X - mouseDragPos.X`n" +
         "`t`tdeltaY := mousePos.Y - mouseDragPos.Y`n" +
         "`t`toverThreshold := math.Abs(float64(deltaX)) >= dragMoveThreshold || math.Abs(float64(deltaY)) >= dragMoveThreshold`n`n" +
         "`t`tif wid, ok := obj.(fyne.Draggable); ok && overThreshold {`n" +
         "`t`t`tw.mouseDragged = wid`n" +
         "`t`t`tw.mouseDraggedOffset = dragOrigin.Subtract(pos)`n" +
         "`t`t`tw.mouseDraggedObjStart = obj.Position()`n" +
         "`t`t`tw.mouseDragStarted = true`n" +
         "`t`t}`n" +
         "`t}") `
        "drag origin lookup"
    $windowSource = Replace-Once $windowSource `
        ("func (w *window) processMouseScrolled(xoff float64, yoff float64) {`n" +
         "`tmousePos := w.mousePos`n" +
         "`tco, pos, _ := w.findObjectAtPositionMatching(w.canvas, mousePos, func(object fyne.CanvasObject) bool {`n" +
         "`t`t_, ok := object.(fyne.Scrollable)`n" +
         "`t`treturn ok`n" +
         "`t})`n" +
         "`tswitch wid := co.(type) {`n" +
         "`tcase fyne.Scrollable:`n" +
         "`t`tif math.Abs(xoff) >= scrollAccelerateCutoff {`n" +
         "`t`t`txoff *= scrollAccelerateRate`n" +
         "`t`t}`n" +
         "`t`tif math.Abs(yoff) >= scrollAccelerateCutoff {`n" +
         "`t`t`tyoff *= scrollAccelerateRate`n" +
         "`t`t}`n`n" +
         "`t`tev := &fyne.ScrollEvent{}`n" +
         "`t`tev.Scrolled = fyne.NewDelta(float32(xoff)*scrollSpeed, float32(yoff)*scrollSpeed)`n" +
         "`t`tev.Position = pos`n" +
         "`t`tev.AbsolutePosition = mousePos`n" +
         "`t`twid.Scrolled(ev)`n" +
         "`t}`n" +
         "}") `
        ("func (w *window) processMouseScrolled(xoff float64, yoff float64) {`n" +
         "`tmousePos := w.mousePos`n" +
         "`tvertical := math.Abs(yoff) >= math.Abs(xoff)`n" +
         "`tco, pos, _ := w.findObjectAtPositionMatching(w.canvas, mousePos, func(object fyne.CanvasObject) bool {`n" +
         "`t`tif _, ok := object.(fyne.Scrollable); !ok {`n" +
         "`t`t`treturn false`n" +
         "`t`t}`n" +
         "`t`tif sc, ok := object.(*container.Scroll); ok {`n" +
         "`t`t`tif sc.Direction == container.ScrollNone || sc.Content == nil {`n" +
         "`t`t`t`treturn false`n" +
         "`t`t`t}`n" +
         "`t`t`tmin := sc.Content.MinSize()`n" +
         "`t`t`tsz := sc.Size()`n" +
         "`t`t`tif vertical {`n" +
         "`t`t`t`tif sc.Direction == container.ScrollHorizontalOnly {`n" +
         "`t`t`t`t`treturn false`n" +
         "`t`t`t`t}`n" +
         "`t`t`t`tmaxY := min.Height - sz.Height`n" +
         "`t`t`t`tif maxY <= 0.5 {`n" +
         "`t`t`t`t`treturn false`n" +
         "`t`t`t`t}`n" +
         "`t`t`t`tif (yoff > 0 && sc.Offset.Y <= 0) || (yoff < 0 && sc.Offset.Y >= maxY) {`n" +
         "`t`t`t`t`treturn false`n" +
         "`t`t`t`t}`n" +
         "`t`t`t} else {`n" +
         "`t`t`t`tif sc.Direction == container.ScrollVerticalOnly {`n" +
         "`t`t`t`t`treturn false`n" +
         "`t`t`t`t}`n" +
         "`t`t`t`tmaxX := min.Width - sz.Width`n" +
         "`t`t`t`tif maxX <= 0.5 {`n" +
         "`t`t`t`t`treturn false`n" +
         "`t`t`t`t}`n" +
         "`t`t`t`tif (xoff > 0 && sc.Offset.X <= 0) || (xoff < 0 && sc.Offset.X >= maxX) {`n" +
         "`t`t`t`t`treturn false`n" +
         "`t`t`t`t}`n" +
         "`t`t`t}`n" +
         "`t`t}`n" +
         "`t`treturn true`n" +
         "`t})`n" +
         "`tswitch wid := co.(type) {`n" +
         "`tcase fyne.Scrollable:`n" +
         "`t`tif math.Abs(xoff) >= scrollAccelerateCutoff {`n" +
         "`t`t`txoff *= scrollAccelerateRate`n" +
         "`t`t}`n" +
         "`t`tif math.Abs(yoff) >= scrollAccelerateCutoff {`n" +
         "`t`t`tyoff *= scrollAccelerateRate`n" +
         "`t`t}`n`n" +
         "`t`tev := &fyne.ScrollEvent{}`n" +
         "`t`tev.Scrolled = fyne.NewDelta(float32(xoff)*scrollSpeed*1.5, float32(yoff)*scrollSpeed*1.5)`n" +
         "`t`tev.Position = pos`n" +
         "`t`tev.AbsolutePosition = mousePos`n" +
         "`t`twid.Scrolled(ev)`n" +
         "`t}`n" +
         "}") `
        "wheel scroll passthrough"

    # A leading underscore keeps generated toolkit files out of `go test ./...`.
    $sourcePath = Join-Path $outputPath "_source"
    [IO.Directory]::CreateDirectory($sourcePath) | Out-Null
    $generatedLoop = Join-Path $sourcePath "loop.go"
    $generatedWindow = Join-Path $sourcePath "window.go"
    $generatedHook = Join-Path $sourcePath "timer_diagnostics_frame.go"
    [IO.File]::WriteAllText($generatedLoop, $loopSource, $utf8)
    [IO.File]::WriteAllText($generatedWindow, $windowSource, $utf8)
    [IO.File]::WriteAllText($generatedHook, [IO.File]::ReadAllText((Join-Path $PSScriptRoot "frame_hook.go.txt")), $utf8)
    & gofmt -w $generatedLoop $generatedWindow $generatedHook
    if ($LASTEXITCODE -ne 0) { throw "Cannot format the Fyne overlay sources." }

    $replace = [ordered]@{}
    $replace[$loopPath] = $generatedLoop
    $replace[$windowPath] = $generatedWindow
    $replace[(Join-Path $driverPath "timer_diagnostics_frame.go")] = $generatedHook
    $overlayPath = Join-Path $outputPath "overlay.json"
    [IO.File]::WriteAllText($overlayPath, (@{ Replace = $replace } | ConvertTo-Json -Depth 5), $utf8)
    Write-Output $overlayPath
} finally {
    Pop-Location
}
