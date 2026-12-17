#!/usr/bin/env bash
# Generate the Fyne v2.6.3 diagnostics overlay on a Linux host.
# This is the Linux equivalent of prepare.ps1: it writes only the requested
# output directory and creates a symlink alias rather than modifying GOMODCACHE.
set -euo pipefail

output_directory=${1:-bin/fyne-diagnostics}
script_directory=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
project_directory=$(cd -- "$script_directory/../.." && pwd)
output_path=$(mkdir -p -- "$output_directory" && cd -- "$output_directory" && pwd)

go_binary=${GO:-go}
gofmt_binary=$(dirname -- "$(command -v -- "$go_binary")")/gofmt

cd -- "$project_directory"
module_json=$("$go_binary" list -m -json fyne.io/fyne/v2)
module_version=$(printf '%s\n' "$module_json" | python3 -c 'import json, sys; print(json.load(sys.stdin)["Version"])')
module_replace=$(printf '%s\n' "$module_json" | python3 -c 'import json, sys; print(json.load(sys.stdin).get("Replace", {}).get("Path", ""))')
module_directory=$(printf '%s\n' "$module_json" | python3 -c 'import json, sys; print(json.load(sys.stdin)["Dir"])')
if [[ $module_version != v2.6.3 || -n $module_replace || ! -d $module_directory ]]; then
    echo "The diagnostics renderer overlay supports unmodified fyne.io/fyne/v2 v2.6.3 only." >&2
    exit 1
fi

module_alias=$output_path/fyne
module_directory=$(cd -- "$module_directory" && pwd)
if [[ -e $module_alias || -L $module_alias ]]; then
    if [[ ! -L $module_alias || $(readlink -f -- "$module_alias") != "$module_directory" ]]; then
        echo "The existing Fyne alias is not the expected symlink: $module_alias" >&2
        exit 1
    fi
else
    ln -s -- "$module_directory" "$module_alias"
fi

python3 - "$module_alias" "$output_path/_source" "$script_directory/frame_hook.go.txt" <<'PY'
import pathlib
import sys

module_alias, source_path, hook_path = map(pathlib.Path, sys.argv[1:])


def replace_once(source, before, after, name):
    count = source.count(before)
    if count != 1:
        raise SystemExit(
            f"Fyne diagnostics patch {name!r} expected one anchor; found {count}. "
            "Review the toolkit changes before building."
        )
    return source.replace(before, after)


driver_path = module_alias / "internal" / "driver" / "glfw"
loop_path = driver_path / "loop.go"
window_path = driver_path / "window.go"
loop_source = loop_path.read_text().replace("\r\n", "\n")
window_source = window_path.read_text().replace("\r\n", "\n")

loop_source = replace_once(
    loop_source,
    "func (d *gLDriver) repaintWindow(w *window) bool {\n",
    "func (d *gLDriver) repaintWindow(w *window) bool {\n"
    "\t// Snapshot the revision-specific callback before any rendering begins.\n"
    "\tonFrameDraw := timerDiagnosticsFrameCallback(w)\n"
    "\tvar drawStarted time.Time\n"
    "\tif onFrameDraw != nil {\n\t\tdrawStarted = time.Now()\n\t}\n",
    "draw start",
)
loop_source = replace_once(
    loop_source,
    "\tif view != nil && visible {\n\t\tview.SwapBuffers()\n\t}",
    "\tif view != nil && visible {\n\t\tview.SwapBuffers()\n"
    "\t\tif onFrameDraw != nil {\n\t\t\tonFrameDraw(drawStarted, time.Now())\n\t\t}\n\t}",
    "visible buffer submission",
)
window_source = replace_once(
    window_source,
    "func (w *window) destroy(d *gLDriver) {\n",
    "func (w *window) destroy(d *gLDriver) {\n\ttimerDiagnosticsFrameCallbacks.Delete(w)\n",
    "window callback cleanup",
)
window_source = replace_once(
    window_source,
    "\tif w.mouseButton != 0 && w.mouseButton != desktop.MouseButtonSecondary && !w.mouseDragStarted {\n"
    "\t\tobj, pos, _ := w.findObjectAtPositionMatching(w.canvas, previousPos, func(object fyne.CanvasObject) bool {\n"
    "\t\t\t_, ok := object.(fyne.Draggable)\n"
    "\t\t\treturn ok\n"
    "\t\t})\n\n"
    "\t\tdeltaX := mousePos.X - mouseDragPos.X\n"
    "\t\tdeltaY := mousePos.Y - mouseDragPos.Y\n"
    "\t\toverThreshold := math.Abs(float64(deltaX)) >= dragMoveThreshold || math.Abs(float64(deltaY)) >= dragMoveThreshold\n\n"
    "\t\tif wid, ok := obj.(fyne.Draggable); ok && overThreshold {\n"
    "\t\t\tw.mouseDragged = wid\n"
    "\t\t\tw.mouseDraggedOffset = previousPos.Subtract(pos)\n"
    "\t\t\tw.mouseDraggedObjStart = obj.Position()\n"
    "\t\t\tw.mouseDragStarted = true\n"
    "\t\t}\n"
    "\t}",
    "\tif w.mouseButton != 0 && w.mouseButton != desktop.MouseButtonSecondary && !w.mouseDragStarted {\n"
    "\t\tdragOrigin := mouseDragPos\n"
    "\t\tif dragOrigin.IsZero() {\n"
    "\t\t\tdragOrigin = previousPos\n"
    "\t\t}\n"
    "\t\tobj, pos, _ := w.findObjectAtPositionMatching(w.canvas, dragOrigin, func(object fyne.CanvasObject) bool {\n"
    "\t\t\t_, ok := object.(fyne.Draggable)\n"
    "\t\t\treturn ok\n"
    "\t\t})\n\n"
    "\t\tdeltaX := mousePos.X - mouseDragPos.X\n"
    "\t\tdeltaY := mousePos.Y - mouseDragPos.Y\n"
    "\t\toverThreshold := math.Abs(float64(deltaX)) >= dragMoveThreshold || math.Abs(float64(deltaY)) >= dragMoveThreshold\n\n"
    "\t\tif wid, ok := obj.(fyne.Draggable); ok && overThreshold {\n"
    "\t\t\tw.mouseDragged = wid\n"
    "\t\t\tw.mouseDraggedOffset = dragOrigin.Subtract(pos)\n"
    "\t\t\tw.mouseDraggedObjStart = obj.Position()\n"
    "\t\t\tw.mouseDragStarted = true\n"
    "\t\t}\n"
    "\t}",
    "drag origin lookup",
)
window_source = replace_once(
    window_source,
    "func (w *window) processMouseScrolled(xoff float64, yoff float64) {\n"
    "\tmousePos := w.mousePos\n"
    "\tco, pos, _ := w.findObjectAtPositionMatching(w.canvas, mousePos, func(object fyne.CanvasObject) bool {\n"
    "\t\t_, ok := object.(fyne.Scrollable)\n"
    "\t\treturn ok\n"
    "\t})\n"
    "\tswitch wid := co.(type) {\n"
    "\tcase fyne.Scrollable:\n"
    "\t\tif math.Abs(xoff) >= scrollAccelerateCutoff {\n"
    "\t\t\txoff *= scrollAccelerateRate\n"
    "\t\t}\n"
    "\t\tif math.Abs(yoff) >= scrollAccelerateCutoff {\n"
    "\t\t\tyoff *= scrollAccelerateRate\n"
    "\t\t}\n\n"
    "\t\tev := &fyne.ScrollEvent{}\n"
    "\t\tev.Scrolled = fyne.NewDelta(float32(xoff)*scrollSpeed, float32(yoff)*scrollSpeed)\n"
    "\t\tev.Position = pos\n"
    "\t\tev.AbsolutePosition = mousePos\n"
    "\t\twid.Scrolled(ev)\n"
    "\t}\n"
    "}",
    "func (w *window) processMouseScrolled(xoff float64, yoff float64) {\n"
    "\tmousePos := w.mousePos\n"
    "\tvertical := math.Abs(yoff) >= math.Abs(xoff)\n"
    "\tco, pos, _ := w.findObjectAtPositionMatching(w.canvas, mousePos, func(object fyne.CanvasObject) bool {\n"
    "\t\tif _, ok := object.(fyne.Scrollable); !ok {\n"
    "\t\t\treturn false\n"
    "\t\t}\n"
    "\t\tif sc, ok := object.(*container.Scroll); ok {\n"
    "\t\t\tif sc.Direction == container.ScrollNone || sc.Content == nil {\n"
    "\t\t\t\treturn false\n"
    "\t\t\t}\n"
    "\t\t\tmin := sc.Content.MinSize()\n"
    "\t\t\tsz := sc.Size()\n"
    "\t\t\tif vertical {\n"
    "\t\t\t\tif sc.Direction == container.ScrollHorizontalOnly {\n"
    "\t\t\t\t\treturn false\n"
    "\t\t\t\t}\n"
    "\t\t\t\tmaxY := min.Height - sz.Height\n"
    "\t\t\t\tif maxY <= 0.5 {\n"
    "\t\t\t\t\treturn false\n"
    "\t\t\t\t}\n"
    "\t\t\t\tif (yoff > 0 && sc.Offset.Y <= 0) || (yoff < 0 && sc.Offset.Y >= maxY) {\n"
    "\t\t\t\t\treturn false\n"
    "\t\t\t\t}\n"
    "\t\t\t} else {\n"
    "\t\t\t\tif sc.Direction == container.ScrollVerticalOnly {\n"
    "\t\t\t\t\treturn false\n"
    "\t\t\t\t}\n"
    "\t\t\t\tmaxX := min.Width - sz.Width\n"
    "\t\t\t\tif maxX <= 0.5 {\n"
    "\t\t\t\t\treturn false\n"
    "\t\t\t\t}\n"
    "\t\t\t\tif (xoff > 0 && sc.Offset.X <= 0) || (xoff < 0 && sc.Offset.X >= maxX) {\n"
    "\t\t\t\t\treturn false\n"
    "\t\t\t\t}\n"
    "\t\t\t}\n"
    "\t\t}\n"
    "\t\treturn true\n"
    "\t})\n"
    "\tswitch wid := co.(type) {\n"
    "\tcase fyne.Scrollable:\n"
    "\t\tif math.Abs(xoff) >= scrollAccelerateCutoff {\n"
    "\t\t\txoff *= scrollAccelerateRate\n"
    "\t\t}\n"
    "\t\tif math.Abs(yoff) >= scrollAccelerateCutoff {\n"
    "\t\t\tyoff *= scrollAccelerateRate\n"
    "\t\t}\n\n"
    "\t\tev := &fyne.ScrollEvent{}\n"
    "\t\tev.Scrolled = fyne.NewDelta(float32(xoff)*scrollSpeed*1.5, float32(yoff)*scrollSpeed*1.5)\n"
    "\t\tev.Position = pos\n"
    "\t\tev.AbsolutePosition = mousePos\n"
    "\t\twid.Scrolled(ev)\n"
    "\t}\n"
    "}",
    "wheel scroll passthrough",
)

source_path.mkdir(parents=True, exist_ok=True)
(source_path / "loop.go").write_text(loop_source)
(source_path / "window.go").write_text(window_source)
(source_path / "timer_diagnostics_frame.go").write_text(hook_path.read_text())
PY

"$gofmt_binary" -w "$output_path/_source/loop.go" "$output_path/_source/window.go" "$output_path/_source/timer_diagnostics_frame.go"
cp go.mod "$output_path/diagnostics.mod"
cp go.sum "$output_path/diagnostics.sum"
"$go_binary" mod edit -modfile="$output_path/diagnostics.mod" "-replace=fyne.io/fyne/v2=$module_alias"

python3 - "$module_alias" "$output_path/_source" "$output_path/overlay.json" <<'PY'
import json
import pathlib
import sys

module_alias, source_path, overlay_path = map(pathlib.Path, sys.argv[1:])
driver_path = module_alias / "internal" / "driver" / "glfw"
overlay = {
    "Replace": {
        str(driver_path / "loop.go"): str(source_path / "loop.go"),
        str(driver_path / "window.go"): str(source_path / "window.go"),
        str(driver_path / "timer_diagnostics_frame.go"): str(source_path / "timer_diagnostics_frame.go"),
    }
}
overlay_path.write_text(json.dumps(overlay, indent=2) + "\n")
PY

printf '%s\n' "$output_path/overlay.json"
