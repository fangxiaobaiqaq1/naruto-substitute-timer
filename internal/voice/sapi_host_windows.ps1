$ErrorActionPreference = 'Stop'
[Console]::InputEncoding = [System.Text.Encoding]::UTF8
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$code = @'
using System;
using System.Globalization;
using System.Speech.Recognition;
using System.Text;

public static class NarutoVoiceHost {
    private static readonly object WriteLock = new object();

    private static string Esc(string s) {
        if (string.IsNullOrEmpty(s)) return "";
        var sb = new StringBuilder(s.Length + 8);
        foreach (char c in s) {
            if (c == '\\') sb.Append("\\\\");
            else if (c == '"') sb.Append("\\\"");
            else if (c == '\n') sb.Append("\\n");
            else if (c == '\r') sb.Append("\\r");
            else if (c == '\t') sb.Append("\\t");
            else sb.Append(c);
        }
        return sb.ToString();
    }

    private static void Emit(string json) {
        lock (WriteLock) {
            Console.Out.WriteLine(json);
            Console.Out.Flush();
        }
    }

    public static void Run(string[] phrases) {
        RecognizerInfo chosen = null;
        foreach (var ri in SpeechRecognitionEngine.InstalledRecognizers()) {
            if (ri.Culture != null && ri.Culture.Name.StartsWith("zh", StringComparison.OrdinalIgnoreCase)) {
                chosen = ri;
                break;
            }
        }
        if (chosen == null) {
            Emit("{\"type\":\"error\",\"message\":\"未检测到 Windows 中文离线语音识别包（zh-CN），请在系统设置-时间和语言-语音中安装\"}");
            return;
        }
        try {
            using (var engine = new SpeechRecognitionEngine(chosen)) {
                var choices = new Choices();
                foreach (var p in phrases) {
                    if (!string.IsNullOrWhiteSpace(p)) choices.Add(p);
                }
                var gb = new GrammarBuilder();
                gb.Culture = chosen.Culture;
                gb.Append(choices);
                var grammar = new Grammar(gb);
                grammar.Name = "NarutoSubTimer";
                engine.LoadGrammar(grammar);
                try {
                    engine.SetInputToDefaultAudioDevice();
                } catch (Exception ex) {
                    Emit("{\"type\":\"error\",\"message\":\"未检测到可用麦克风或权限未开启：" + Esc(ex.Message) + "\"}");
                    return;
                }
                engine.InitialSilenceTimeout = TimeSpan.Zero;
                engine.BabbleTimeout = TimeSpan.Zero;
                engine.EndSilenceTimeout = TimeSpan.FromMilliseconds(220);
                engine.EndSilenceTimeoutAmbiguous = TimeSpan.FromMilliseconds(320);

                engine.SpeechRecognized += (sender, e) => {
                    if (e.Result == null || string.IsNullOrWhiteSpace(e.Result.Text)) return;
                    string conf = e.Result.Confidence.ToString("0.000", CultureInfo.InvariantCulture);
                    Emit("{\"type\":\"heard\",\"text\":\"" + Esc(e.Result.Text) + "\",\"conf\":" + conf + "}");
                };

                engine.RecognizeAsync(RecognizeMode.Multiple);
                Emit("{\"type\":\"ready\",\"recognizer\":\"" + Esc(chosen.Id) + "\"}");

                string line;
                while ((line = Console.In.ReadLine()) != null) {
                    if (line.Trim().Equals("quit", StringComparison.OrdinalIgnoreCase)) break;
                }
                try { engine.RecognizeAsyncCancel(); } catch {}
            }
        } catch (Exception ex) {
            Emit("{\"type\":\"error\",\"message\":\"语音识别引擎启动失败：" + Esc(ex.Message) + "\"}");
        }
    }
}
'@
try {
    Add-Type -TypeDefinition $code -ReferencedAssemblies @('System.Speech') -Language CSharp
    $b64 = [Console]::In.ReadLine()
    if ([string]::IsNullOrWhiteSpace($b64)) { exit 0 }
    $jsonText = [System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String($b64))
    $phrases = ConvertFrom-Json $jsonText
    [NarutoVoiceHost]::Run([string[]]@($phrases))
} catch {
    $msg = ($_.Exception.Message -replace '\\','\\\\' -replace '"','\"' -replace '[\r\n]+',' ')
    [Console]::Out.WriteLine('{"type":"error","message":"语音宿主机初始化失败：' + $msg + '"}')
    [Console]::Out.Flush()
}
