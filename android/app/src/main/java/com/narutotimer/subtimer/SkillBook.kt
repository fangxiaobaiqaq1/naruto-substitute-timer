package com.narutotimer.subtimer

import android.content.Context
import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.InputStreamReader
import kotlin.math.abs
import kotlin.math.max

data class NinjaSkills(
    val ninjaId: Int,
    val ninjaName: String,
    val skill1Name: String,
    val skill1Seconds: Double,
    val skill2Name: String,
    val skill2Seconds: Double,
    val estimated1: Boolean = false,
    val estimated2: Boolean = false,
)

data class SecretScroll(
    val id: Int,
    val name: String,
    val shortName: String,
    val maxLevelSeconds: Double,
    val lv1Seconds: Double,
    val aliases: List<String>,
)

data class SummonBeast(
    val name: String,
    val popular: Boolean = false,
    val aliases: List<String> = emptyList(),
    val custom: Boolean = false,
)

data class SummonOverride(
    val aliases: List<String> = emptyList(),
) {
    fun isEmpty(): Boolean = aliases.isEmpty()
}

data class NinjaOverride(
    val skill1Sec: Double = 0.0,
    val skill2Sec: Double = 0.0,
    val skill1Aliases: List<String> = emptyList(),
    val skill2Aliases: List<String> = emptyList(),
) {
    fun isEmpty(): Boolean =
        skill1Sec <= 0.0 && skill2Sec <= 0.0 && skill1Aliases.isEmpty() && skill2Aliases.isEmpty()
}

data class ScrollOverride(
    val seconds: Double = 0.0,
    val aliases: List<String> = emptyList(),
) {
    fun isEmpty(): Boolean = seconds <= 0.0 && aliases.isEmpty()
}

data class CustomKeywords(
    val skill1: List<String> = emptyList(),
    val skill2: List<String> = emptyList(),
    val scroll: List<String> = emptyList(),
    val summon: List<String> = emptyList(),
    val reset: List<String> = emptyList(),
)

/** JSON serialization helpers for user overrides stored in SharedPreferences. */
object OverridesCodec {
    fun parseAliasList(raw: String): List<String> {
        if (raw.isBlank()) return emptyList()
        val seen = LinkedHashSet<String>()
        raw.split(',', '，', ';', '；', '/', '|', '\n', '\r', ' ', '\t')
            .map { it.trim() }
            .filter { it.isNotEmpty() }
            .forEach { seen += it }
        return seen.toList()
    }

    fun formatAliasList(list: List<String>): String = list.joinToString("，")

    fun decodeCustomKeywords(json: String): CustomKeywords {
        if (json.isBlank()) return CustomKeywords()
        return runCatching {
            val o = JSONObject(json)
            CustomKeywords(
                skill1 = o.optStringList("skill1"),
                skill2 = o.optStringList("skill2"),
                scroll = o.optStringList("scroll"),
                summon = o.optStringList("summon"),
                reset = o.optStringList("reset"),
            )
        }.getOrDefault(CustomKeywords())
    }

    fun encodeCustomKeywords(kw: CustomKeywords): String {
        val o = JSONObject()
        o.put("skill1", JSONArray(kw.skill1))
        o.put("skill2", JSONArray(kw.skill2))
        o.put("scroll", JSONArray(kw.scroll))
        o.put("summon", JSONArray(kw.summon))
        o.put("reset", JSONArray(kw.reset))
        return o.toString()
    }

    fun decodeNinjaOverrides(json: String): MutableMap<String, NinjaOverride> {
        val out = LinkedHashMap<String, NinjaOverride>()
        if (json.isBlank()) return out
        runCatching {
            val root = JSONObject(json)
            val keys = root.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                val o = root.optJSONObject(k) ?: continue
                val ov = NinjaOverride(
                    skill1Sec = o.optDouble("skill1Sec", 0.0).takeIf { it.isFinite() && it > 0 } ?: 0.0,
                    skill2Sec = o.optDouble("skill2Sec", 0.0).takeIf { it.isFinite() && it > 0 } ?: 0.0,
                    skill1Aliases = o.optStringList("skill1Aliases"),
                    skill2Aliases = o.optStringList("skill2Aliases"),
                )
                if (!ov.isEmpty()) out[k] = ov
            }
        }
        return out
    }

    fun encodeNinjaOverrides(map: Map<String, NinjaOverride>): String {
        val root = JSONObject()
        for ((k, v) in map) {
            if (v.isEmpty()) continue
            val o = JSONObject()
            if (v.skill1Sec > 0) o.put("skill1Sec", v.skill1Sec)
            if (v.skill2Sec > 0) o.put("skill2Sec", v.skill2Sec)
            if (v.skill1Aliases.isNotEmpty()) o.put("skill1Aliases", JSONArray(v.skill1Aliases))
            if (v.skill2Aliases.isNotEmpty()) o.put("skill2Aliases", JSONArray(v.skill2Aliases))
            root.put(k, o)
        }
        return root.toString()
    }

    fun decodeScrollOverrides(json: String): MutableMap<String, ScrollOverride> {
        val out = LinkedHashMap<String, ScrollOverride>()
        if (json.isBlank()) return out
        runCatching {
            val root = JSONObject(json)
            val keys = root.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                val o = root.optJSONObject(k) ?: continue
                val ov = ScrollOverride(
                    seconds = o.optDouble("seconds", 0.0).takeIf { it.isFinite() && it > 0 } ?: 0.0,
                    aliases = o.optStringList("aliases"),
                )
                if (!ov.isEmpty()) out[k] = ov
            }
        }
        return out
    }

    fun encodeScrollOverrides(map: Map<String, ScrollOverride>): String {
        val root = JSONObject()
        for ((k, v) in map) {
            if (v.isEmpty()) continue
            val o = JSONObject()
            if (v.seconds > 0) o.put("seconds", v.seconds)
            if (v.aliases.isNotEmpty()) o.put("aliases", JSONArray(v.aliases))
            root.put(k, o)
        }
        return root.toString()
    }

    fun decodeSummonOverrides(json: String): MutableMap<String, SummonOverride> {
        val out = LinkedHashMap<String, SummonOverride>()
        if (json.isBlank()) return out
        runCatching {
            val root = JSONObject(json)
            val keys = root.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                val o = root.optJSONObject(k) ?: continue
                val ov = SummonOverride(aliases = o.optStringList("aliases"))
                if (!ov.isEmpty()) out[k] = ov
            }
        }
        return out
    }

    fun encodeSummonOverrides(map: Map<String, SummonOverride>): String {
        val root = JSONObject()
        for ((k, v) in map) {
            if (v.isEmpty()) continue
            val o = JSONObject()
            o.put("aliases", JSONArray(v.aliases))
            root.put(k, o)
        }
        return root.toString()
    }

    fun decodeStringList(json: String): MutableList<String> {
        val out = ArrayList<String>()
        if (json.isBlank()) return out
        runCatching {
            val arr = JSONArray(json)
            for (i in 0 until arr.length()) {
                val s = arr.optString(i).trim()
                if (s.isNotEmpty()) out += s
            }
        }
        return out
    }

    fun encodeStringList(list: List<String>): String = JSONArray(list).toString()

    private fun JSONObject.optStringList(key: String): List<String> {
        val arr = optJSONArray(key) ?: return emptyList()
        val out = ArrayList<String>(arr.length())
        for (i in 0 until arr.length()) {
            val s = arr.optString(i).trim()
            if (s.isNotEmpty()) out += s
        }
        return out
    }
}

/**
 * Embedded official game skill catalog + 54 Lv.30 max-level secret scrolls + 20,918-char
 * Hanzi-to-ppinyin converter for sherpa-onnx Zipformer 3.3M open-vocabulary Chinese KWS.
 */
class SkillBook private constructor(context: Context) {
    private val appCtx = context.applicationContext
    private val byNormName = LinkedHashMap<String, NinjaSkills>()
    private val byId = HashMap<Int, NinjaSkills>()
    private val ninjaList = ArrayList<NinjaSkills>()
    private val scrollList = ArrayList<SecretScroll>()
    private val scrollByAlias = HashMap<String, SecretScroll>()
    private val summonList = ArrayList<SummonBeast>()
    private val defaultStarredScrollList = ArrayList<String>()
    private val defaultStarredSummonList = ArrayList<String>()
    val summonDefaultSeconds: Double
    val summonAliases: List<String>

    // Lazy-loaded 20,918-entry char -> ppinyin / toneless fuzzy syllable maps.
    @Volatile private var pinyinMap: HashMap<Char, String>? = null
    @Volatile private var fuzzyMap: HashMap<Char, String>? = null

    init {
        val rawById = HashMap<Int, NinjaSkills>()
        val rawByNorm = HashMap<String, NinjaSkills>()

        // 1. Load vision_catalog.json (685+ ninjas with slot 201 / 301 skill names & CDs).
        runCatching {
            val text = readAsset("game/vision_catalog.json")
            val root = JSONObject(text)
            val arr = root.optJSONArray("ninjas")
            if (arr != null) {
                for (i in 0 until arr.length()) {
                    val o = arr.optJSONObject(i) ?: continue
                    val id = o.optInt("ninjaId", 0)
                    val name = o.optString("name").trim()
                    val skills = o.optJSONArray("skills") ?: continue
                    var s1Name = ""
                    var s1Sec = 0.0
                    var s2Name = ""
                    var s2Sec = 0.0
                    for (j in 0 until skills.length()) {
                        val sk = skills.optJSONObject(j) ?: continue
                        val slot = sk.optInt("slot", 0)
                        val sec = sk.optDouble("seconds", 0.0).takeIf { it.isFinite() && it > 0 } ?: 0.0
                        val sName = sk.optString("name").trim()
                        if (slot == 201 && s1Sec <= 0.0) {
                            s1Name = sName
                            s1Sec = sec
                        } else if (slot == 301 && s2Sec <= 0.0) {
                            s2Name = sName
                            s2Sec = sec
                        }
                    }
                    if (s1Sec <= 0.0 && s2Sec <= 0.0) continue
                    val entry = NinjaSkills(
                        ninjaId = id,
                        ninjaName = name,
                        skill1Name = s1Name.ifEmpty { "一技能" },
                        skill1Seconds = if (s1Sec > 0) s1Sec else DEFAULT_SKILL1_SECONDS,
                        skill2Name = s2Name.ifEmpty { "二技能" },
                        skill2Seconds = if (s2Sec > 0) s2Sec else DEFAULT_SKILL2_SECONDS,
                        estimated1 = s1Sec <= 0.0,
                        estimated2 = s2Sec <= 0.0,
                    )
                    if (id > 0) rawById.putIfAbsent(id, entry)
                    if (name.isNotEmpty() && !isPlaceholderCatalogName(name)) {
                        rawByNorm.putIfAbsent(normKey(name), entry)
                    }
                }
            }
        }.onFailure { Log.w(TAG, "load vision_catalog failed", it) }

        // 2. Load avatars/index.json (canonical A/S ninjas + skins mapped via id*10 or baseNinjaId*10).
        val addedNorms = HashSet<String>()
        runCatching {
            val text = readAsset("avatars/index.json")
            val root = JSONObject(text)
            val entries = root.optJSONArray("entries")
            if (entries != null) {
                for (i in 0 until entries.length()) {
                    val e = entries.optJSONObject(i) ?: continue
                    val canonical = e.optString("canonicalName").trim()
                    if (canonical.isEmpty()) continue
                    val idInt = e.optString("id").trim().toIntOrNull() ?: 0
                    val baseInt = e.optString("baseNinjaId").trim().toIntOrNull() ?: 0
                    val matched = rawById[idInt * 10]
                        ?: rawById[idInt]
                        ?: (if (baseInt > 0) rawById[baseInt * 10] ?: rawById[baseInt] else null)
                        ?: rawByNorm[normKey(canonical)]
                        ?: rawByNorm[normKey(e.optString("baseNinjaName"))]
                    val item = if (matched != null) {
                        matched.copy(
                            ninjaId = if (idInt > 0) idInt else matched.ninjaId,
                            ninjaName = canonical,
                        )
                    } else {
                        NinjaSkills(
                            ninjaId = idInt,
                            ninjaName = canonical,
                            skill1Name = "一技能",
                            skill1Seconds = DEFAULT_SKILL1_SECONDS,
                            skill2Name = "二技能",
                            skill2Seconds = DEFAULT_SKILL2_SECONDS,
                            estimated1 = true,
                            estimated2 = true,
                        )
                    }
                    val nk = normKey(canonical)
                    byNormName[nk] = item
                    if (idInt > 0) byId[idInt] = item
                    if (addedNorms.add(nk)) ninjaList += item
                }
            }
        }.onFailure { Log.w(TAG, "load avatars/index failed", it) }

        // Append remaining valid ninjas from vision_catalog that aren't in A/S index (e.g. B/C ninjas).
        for ((nk, item) in rawByNorm) {
            if (addedNorms.add(nk)) {
                byNormName[nk] = item
                ninjaList += item
            }
        }
        ninjaList.sortBy { it.ninjaName }

        // 3. Load secret_scrolls.json (54 Lv.30 max-level scrolls + structured summons + default stars).
        var summonSec = DEFAULT_SUMMON_SECONDS
        val sAliases = ArrayList<String>()
        val seenSummonWord = HashSet<String>()
        fun addSummonWord(w: String) {
            val clean = w.trim()
            if (clean.isNotEmpty() && seenSummonWord.add(clean)) sAliases += clean
        }
        runCatching {
            val text = readAsset("game/secret_scrolls.json")
            val root = JSONObject(text)
            val sc = root.optDouble("summonCooldownSeconds", DEFAULT_SUMMON_SECONDS)
            if (sc.isFinite() && sc > 0) summonSec = sc
            val defStars = root.optJSONArray("defaultStarredScrolls")
            if (defStars != null) {
                for (i in 0 until defStars.length()) {
                    val s = defStars.optString(i).trim()
                    if (s.isNotEmpty()) defaultStarredScrollList += s
                }
            }
            val smArr = root.optJSONArray("summons")
            if (smArr != null) {
                for (i in 0 until smArr.length()) {
                    val o = smArr.optJSONObject(i) ?: continue
                    val name = o.optString("name").trim()
                    if (name.isEmpty()) continue
                    val popular = o.optBoolean("popular", false)
                    val als = ArrayList<String>()
                    val alArr = o.optJSONArray("aliases")
                    if (alArr != null) {
                        for (j in 0 until alArr.length()) {
                            val a = alArr.optString(j).trim()
                            if (a.isNotEmpty()) {
                                als += a
                                addSummonWord(a)
                            }
                        }
                    }
                    addSummonWord(name)
                    if (popular) defaultStarredSummonList += name
                    summonList += SummonBeast(name = name, popular = popular, aliases = als, custom = false)
                }
            }
            val sa = root.optJSONArray("summonAliases")
            if (sa != null) {
                for (i in 0 until sa.length()) addSummonWord(sa.optString(i))
            }
            val arr = root.optJSONArray("scrolls")
            if (arr != null) {
                for (i in 0 until arr.length()) {
                    val o = arr.optJSONObject(i) ?: continue
                    val shortName = o.optString("shortName").trim()
                    val name = o.optString("name").trim()
                    val maxSec = o.optDouble("maxLevelSeconds", 25.0)
                    val lv1Sec = o.optDouble("lv1Seconds", maxSec)
                    val aliases = ArrayList<String>()
                    val al = o.optJSONArray("aliases")
                    if (al != null) {
                        for (j in 0 until al.length()) {
                            val a = al.optString(j).trim()
                            if (a.isNotEmpty()) aliases += a
                        }
                    }
                    if (shortName.isEmpty()) continue
                    val scroll = SecretScroll(
                        id = o.optInt("id", 0),
                        name = name.ifEmpty { shortName },
                        shortName = shortName,
                        maxLevelSeconds = maxSec,
                        lv1Seconds = lv1Sec,
                        aliases = aliases,
                    )
                    scrollList += scroll
                    scrollByAlias[normKey(shortName)] = scroll
                    scrollByAlias[normKey(name)] = scroll
                    for (a in aliases) scrollByAlias[normKey(a)] = scroll
                }
            }
        }.onFailure { Log.w(TAG, "load secret_scrolls failed", it) }

        if (summonList.isEmpty()) {
            summonList += SummonBeast("通灵", true, listOf("通灵", "通灵兽", "交通灵"))
            summonList += SummonBeast("熊猫", true, listOf("熊猫", "忍熊"))
            summonList += SummonBeast("螃蟹", true, listOf("螃蟹"))
            summonList += SummonBeast("猿魔", true, listOf("猿魔"))
            defaultStarredSummonList += listOf("通灵", "熊猫", "螃蟹", "猿魔")
        }
        summonDefaultSeconds = summonSec
        summonAliases = if (sAliases.isNotEmpty()) sAliases else listOf("通灵", "通灵兽", "交通灵")
    }

    fun summons(customSummons: List<String> = emptyList()): List<SummonBeast> {
        val out = ArrayList<SummonBeast>(summonList.size + customSummons.size)
        val seen = HashSet<String>()
        for (sm in summonList) {
            if (seen.add(normKey(sm.name))) out += sm
        }
        for (raw in customSummons) {
            val name = raw.trim()
            val nk = normKey(name)
            if (nk.isNotEmpty() && seen.add(nk)) {
                out += SummonBeast(name = name, popular = false, aliases = listOf(name), custom = true)
            }
        }
        return out
    }

    fun searchSummons(query: String, customSummons: List<String> = emptyList()): List<SummonBeast> {
        val all = summons(customSummons)
        val q = normKey(query)
        if (q.isEmpty()) return all
        return all.filter { sm ->
            normKey(sm.name).contains(q) || sm.aliases.any { normKey(it).contains(q) }
        }
    }

    fun defaultStarredScrolls(): List<String> =
        if (defaultStarredScrollList.isNotEmpty()) defaultStarredScrollList.toList()
        else listOf("霸体", "解术·散", "气旋", "解术·复", "查克拉", "冻雪", "扦插", "地动", "雷电击", "风杀阵")

    fun defaultStarredSummons(): List<String> =
        if (defaultStarredSummonList.isNotEmpty()) defaultStarredSummonList.toList()
        else listOf("通灵", "熊猫", "螃蟹", "猿魔", "二尾", "梦貘", "蜃", "蛞蝓", "万蛇")

    fun allNinjas(): List<NinjaSkills> = ninjaList

    fun lookupNinja(name: String): NinjaSkills? {
        val trimmed = name.trim()
        if (trimmed.isEmpty()) return null
        val nk = normKey(trimmed)
        byNormName[nk]?.let { return it }
        // Fallback: strip bracket skin suffix e.g. 波风水门[皮肤] -> 波风水门
        val bracket = trimmed.indexOf('[')
        if (bracket > 0) {
            byNormName[normKey(trimmed.substring(0, bracket))]?.let { return it }
        }
        return null
    }

    fun searchNinjas(query: String): List<NinjaSkills> {
        val q = normKey(query)
        if (q.isEmpty()) return ninjaList
        val out = ArrayList<NinjaSkills>()
        for (n in ninjaList) {
            if (normKey(n.ninjaName).contains(q) ||
                normKey(n.skill1Name).contains(q) ||
                normKey(n.skill2Name).contains(q) ||
                n.ninjaId.toString().contains(q)
            ) {
                out += n
            }
        }
        return out
    }

    fun scrolls(): List<SecretScroll> = scrollList

    fun lookupScroll(query: String): SecretScroll? {
        val nk = normKey(query)
        if (nk.isEmpty()) return null
        return scrollByAlias[nk]
    }

    fun searchScrolls(query: String): List<SecretScroll> {
        val q = normKey(query)
        if (q.isEmpty()) return scrollList
        val out = ArrayList<SecretScroll>()
        for (sc in scrollList) {
            if (normKey(sc.shortName).contains(q) ||
                normKey(sc.name).contains(q) ||
                sc.aliases.any { normKey(it).contains(q) }
            ) {
                out += sc
            }
        }
        return out
    }

    fun defaultScroll(): SecretScroll =
        lookupScroll("霸体") ?: scrollList.firstOrNull()
            ?: SecretScroll(939040, "禁术·阴愈伤灭", "霸体", 35.0, 44.0, listOf("霸体"))

    /** Converts arbitrary Chinese/digit/letter phrase (e.g. "曼波", "1", "飞雷神") to ppinyin tokens. */
    fun phraseToPPinyin(phrase: String): String {
        val map = ensurePinyinMap()
        val tokens = ArrayList<String>()
        for (ch in phrase.trim()) {
            val mapped = when (ch) {
                '0' -> map['零']
                '1' -> map['一']
                '2' -> map['二']
                '3' -> map['三']
                '4' -> map['四']
                '5' -> map['五']
                '6' -> map['六']
                '7' -> map['七']
                '8' -> map['八']
                '9' -> map['九']
                'a', 'A' -> map['阿']
                'b', 'B' -> map['比']
                'c', 'C' -> map['西']
                'd', 'D' -> map['迪']
                'e', 'E' -> map['伊']
                'f', 'F' -> map['夫']
                'g', 'G' -> map['吉']
                'q', 'Q' -> map['秋']
                'r', 'R' -> map['阿']
                's', 'S' -> map['思']
                'w', 'W' -> map['瓦']
                'x', 'X' -> map['西']
                'z', 'Z' -> map['自']
                else -> map[ch]
            }
            if (!mapped.isNullOrEmpty()) tokens += mapped
        }
        return tokens.joinToString(" ")
    }

    /**
     * Builds sherpa-onnx inline keywords string ('/' separated for KeywordSpotter.createStream).
     * Each entry encodes ppinyin tokens, adaptive boost/threshold, and @Tag label.
     */
    fun buildInlineKwsKeywords(phrases: List<String>, baseThreshold: Float): String {
        val seen = HashSet<String>()
        val items = ArrayList<String>()
        val clampedBase = baseThreshold.coerceIn(0.10f, 0.70f)
        for (raw in phrases) {
            val clean = raw.trim().replace("/", "").replace("\n", "")
            if (clean.isEmpty()) continue
            val pp = phraseToPPinyin(clean)
            if (pp.isEmpty()) continue
            val key = "$pp@@$clean"
            if (!seen.add(key)) continue
            // Count syllables (approximate from non-blank chars). Short 1-2 char words need stricter threshold.
            val charLen = clean.count { !it.isWhitespace() && it != '·' && it != '-' }
            val (boost, thresh) = when {
                charLen <= 1 -> 1.0f to max(clampedBase + 0.18f, 0.42f).coerceAtMost(0.75f)
                charLen == 2 -> 1.5f to max(clampedBase + 0.04f, 0.28f).coerceAtMost(0.70f)
                else -> 1.8f to clampedBase
            }
            val fmtBoost = String.format(java.util.Locale.US, "%.2f", boost)
            val fmtThresh = String.format(java.util.Locale.US, "%.2f", thresh)
            items += "$pp :$fmtBoost #$fmtThresh @$clean"
        }
        return items.joinToString("/")
    }

    /** Converts text to toneless accent-tolerant fuzzy syllables + exclusive end indices in text. */
    fun toFuzzySyllablesWithSpans(text: String): Pair<List<String>, IntArray> {
        val fm = ensureFuzzyMap()
        val syls = ArrayList<String>(text.length)
        val ends = IntArray(text.length)
        var count = 0
        for (i in text.indices) {
            val ch = text[i]
            if (ch.isWhitespace()) continue
            val mapped = when (ch) {
                '0' -> "lin"
                '1' -> "yi"
                '2' -> "er"
                '3' -> "san"
                '4' -> "si"
                '5' -> "wu"
                '6' -> "liu"
                '7' -> "qi"
                '8' -> "ba"
                '9' -> "jiu"
                else -> {
                    val f = fm[ch]
                    if (f != null) f
                    else if (ch in 'a'..'z' || ch in 'A'..'Z') ch.lowercaseChar().toString()
                    else null
                }
            }
            if (!mapped.isNullOrEmpty()) {
                syls += mapped
                ends[count++] = i + 1
            }
        }
        return syls to ends.copyOf(count)
    }

    fun toFuzzySyllables(phrase: String): List<String> = toFuzzySyllablesWithSpans(phrase).first

    private fun ensureFuzzyMap(): HashMap<Char, String> {
        fuzzyMap?.let { return it }
        ensurePinyinMap()
        return fuzzyMap ?: HashMap()
    }

    private fun ensurePinyinMap(): HashMap<Char, String> {
        pinyinMap?.let { return it }
        synchronized(this) {
            pinyinMap?.let { return it }
            val map = HashMap<Char, String>(24000)
            val fmap = HashMap<Char, String>(24000)
            runCatching {
                appCtx.assets.open("game/hanzi_ppinyin.tsv").use { stream ->
                    BufferedReader(InputStreamReader(stream, Charsets.UTF_8)).useLines { lines ->
                        for (line in lines) {
                            val tab = line.indexOf('\t')
                            if (tab == 1) {
                                val ch = line[0]
                                val py = line.substring(2).trim()
                                if (py.isNotEmpty()) {
                                    map[ch] = py
                                    val f = normalizeFuzzySyllable(py)
                                    if (f.isNotEmpty()) fmap[ch] = f
                                }
                            }
                        }
                    }
                }
            }.onFailure { Log.w(TAG, "load hanzi_ppinyin.tsv failed", it) }
            fuzzyMap = fmap
            pinyinMap = map
            return map
        }
    }

    private fun readAsset(path: String): String =
        appCtx.assets.open(path).bufferedReader(Charsets.UTF_8).use { it.readText() }

    companion object {
        private const val TAG = "SkillBook"
        const val DEFAULT_SKILL1_SECONDS = 10.0
        const val DEFAULT_SKILL2_SECONDS = 10.0
        const val DEFAULT_SUMMON_SECONDS = 15.0

        @Volatile private var instance: SkillBook? = null

        fun get(context: Context): SkillBook {
            instance?.let { return it }
            return synchronized(this) {
                instance ?: SkillBook(context).also { instance = it }
            }
        }

        fun normKey(raw: String): String {
            if (raw.isEmpty()) return ""
            val sb = StringBuilder(raw.length)
            for (ch in raw) {
                if (ch.isWhitespace()) continue
                if (ch in "·•・.-_—:：()（）【】[]《》「」『』/\\,，;；!！?？") continue
                sb.append(ch.lowercaseChar())
            }
            return sb.toString()
        }

        fun formatSeconds(sec: Double): String {
            val rounded = Math.round(sec * 10.0) / 10.0
            return if (abs(rounded - Math.round(rounded)) < 0.05) {
                "${Math.round(rounded)}s"
            } else {
                String.format(java.util.Locale.US, "%.1fs", rounded)
            }
        }

        private fun isPlaceholderCatalogName(name: String): Boolean =
            name == "替身术" || name.startsWith("密卷技") || name.startsWith("秘卷技") ||
                name.startsWith("通灵兽技") || name.startsWith("火遁·豪火球")

        fun normalizeFuzzySyllable(pp: String): String {
            val sb = StringBuilder(pp.length)
            for (ch in pp) {
                when (ch) {
                    ' ' -> continue
                    'ā', 'á', 'ǎ', 'à' -> sb.append('a')
                    'ē', 'é', 'ě', 'è' -> sb.append('e')
                    'ī', 'í', 'ǐ', 'ì' -> sb.append('i')
                    'ō', 'ó', 'ǒ', 'ò' -> sb.append('o')
                    'ū', 'ú', 'ǔ', 'ù' -> sb.append('u')
                    'ǖ', 'ǘ', 'ǚ', 'ǜ', 'ü' -> sb.append('v')
                    'ń', 'ň', 'ǹ' -> sb.append('n')
                    'ḿ' -> sb.append('m')
                    else -> sb.append(ch.lowercaseChar())
                }
            }
            var s = sb.toString()
            if (s.isEmpty()) return ""
            when {
                s.startsWith("zh") -> s = "z" + s.substring(2)
                s.startsWith("ch") -> s = "c" + s.substring(2)
                s.startsWith("sh") -> s = "s" + s.substring(2)
            }
            if (s.endsWith("ing") || s.endsWith("eng")) {
                s = s.substring(0, s.length - 1)
            }
            return s
        }

        /** Bounded regional-accent equivalence bucket (l↔n, f↔h, b↔p, d↔t, g↔k, j↔q, z↔c, an↔ang). */
        fun dialectSoftSyllable(fuzzy: String): String {
            var s = fuzzy.trim().lowercase()
            if (s.isEmpty()) return ""
            s = when (s[0]) {
                'p' -> "b" + s.substring(1)
                't' -> "d" + s.substring(1)
                'k' -> "g" + s.substring(1)
                'q' -> "j" + s.substring(1)
                'c' -> "z" + s.substring(1)
                'n' -> "l" + s.substring(1)
                'h' -> "f" + s.substring(1)
                else -> s
            }
            if (s.endsWith("ang") && s.length > 3) {
                s = s.substring(0, s.length - 1)
            }
            return s
        }
    }
}

enum class VoiceCommandKind { NONE, SKILL1, SKILL2, SCROLL, SCROLL_NAMED, SUMMON, RESET }

data class VoiceCommand(
    val kind: VoiceCommandKind,
    val scrollName: String = "",
    val matchedText: String = "",
)

data class StreamVoiceHit(
    val command: VoiceCommand,
    val spokenText: String,
)

/**
 * Maps streaming Chinese ASR transcripts to companion timer commands using
 * exact matching + toneless accent-tolerant fuzzy pinyin sequence matching
 * (so "漫波"->"曼波", "而技能"->"二技能", "通林"->"通灵", "密卷"->"秘卷", "螃蟹" all hit 100%).
 */
class VoiceCommandParser(private val book: SkillBook) {
    private data class FuzzyRule(
        val phrase: String,
        val syls: List<String>,
        val softSyls: List<String>,
        val cmd: VoiceCommand,
        val priority: Int,
    )

    private val lock = Any()
    private var custom = CustomKeywords()
    private var opponentNinja = ""
    private var ninjaOverrides: Map<String, NinjaOverride> = emptyMap()
    private var scrollOverrides: Map<String, ScrollOverride> = emptyMap()
    private var customSummons: List<String> = emptyList()
    private var summonOverrides: Map<String, SummonOverride> = emptyMap()

    private val multiRules = ArrayList<FuzzyRule>()
    private val singleRules = ArrayList<FuzzyRule>()

    init {
        rebuildLocked()
    }

    fun configure(
        customKeywords: CustomKeywords,
        opponent: String,
        ninjaOvs: Map<String, NinjaOverride>,
        scrollOvs: Map<String, ScrollOverride>,
        customSumList: List<String> = emptyList(),
        summonOvs: Map<String, SummonOverride> = emptyMap(),
    ) = synchronized(lock) {
        custom = customKeywords
        opponentNinja = opponent.trim()
        ninjaOverrides = ninjaOvs
        scrollOverrides = scrollOvs
        customSummons = customSumList
        summonOverrides = summonOvs
        rebuildLocked()
    }

    private fun rebuildLocked() {
        multiRules.clear()
        singleRules.clear()
        val seenMulti = HashMap<String, Int>()
        val seenSingle = HashMap<String, Int>()

        fun register(phrase: String, cmd: VoiceCommand, allowSingle: Boolean, priority: Int) {
            val clean = phrase.trim()
            if (clean.isEmpty()) return
            val syls = book.toFuzzySyllables(clean)
            val softSyls = syls.map { SkillBook.dialectSoftSyllable(it) }
            if (syls.size >= 2) {
                val key = syls.joinToString(" ")
                val rule = FuzzyRule(clean, syls, softSyls, cmd.copy(matchedText = clean), priority)
                val prev = seenMulti[key]
                if (prev == null) {
                    seenMulti[key] = multiRules.size
                    multiRules += rule
                } else if (priority > multiRules[prev].priority) {
                    multiRules[prev] = rule
                }
            } else if (syls.size == 1 && allowSingle) {
                val key = syls[0]
                val rule = FuzzyRule(clean, syls, softSyls, cmd.copy(matchedText = clean), priority)
                val prev = seenSingle[key]
                if (prev == null) {
                    seenSingle[key] = singleRules.size
                    singleRules += rule
                } else if (priority > singleRules[prev].priority) {
                    singleRules[prev] = rule
                }
            }
        }

        // 1. User global custom triggers (highest priority; allows single char like "1", "2").
        custom.skill1.forEach { register(it, VoiceCommand(VoiceCommandKind.SKILL1), true, 200) }
        custom.skill2.forEach { register(it, VoiceCommand(VoiceCommandKind.SKILL2), true, 200) }
        custom.scroll.forEach { register(it, VoiceCommand(VoiceCommandKind.SCROLL), true, 200) }
        custom.summon.forEach { register(it, VoiceCommand(VoiceCommandKind.SUMMON), true, 200) }
        custom.reset.forEach { register(it, VoiceCommand(VoiceCommandKind.RESET), true, 200) }

        // 2. Current opponent ninja nicknames + official skill names.
        if (opponentNinja.isNotEmpty()) {
            val info = book.lookupNinja(opponentNinja)
            val keyName = info?.ninjaName ?: opponentNinja
            val ov = ninjaOverrides[keyName] ?: ninjaOverrides[opponentNinja]
            if (ov != null) {
                ov.skill1Aliases.forEach { register(it, VoiceCommand(VoiceCommandKind.SKILL1), true, 180) }
                ov.skill2Aliases.forEach { register(it, VoiceCommand(VoiceCommandKind.SKILL2), true, 180) }
            }
            if (info != null) {
                extractSkillPhrases(info.skill1Name).forEach { register(it, VoiceCommand(VoiceCommandKind.SKILL1), false, 150) }
                extractSkillPhrases(info.skill2Name).forEach { register(it, VoiceCommand(VoiceCommandKind.SKILL2), false, 150) }
            }
        } else {
            for (ov in ninjaOverrides.values) {
                ov.skill1Aliases.forEach { register(it, VoiceCommand(VoiceCommandKind.SKILL1), true, 140) }
                ov.skill2Aliases.forEach { register(it, VoiceCommand(VoiceCommandKind.SKILL2), true, 140) }
            }
        }

        // 3. Built-in base triggers.
        BUILTIN_SKILL1.forEach { register(it, VoiceCommand(VoiceCommandKind.SKILL1), false, 100) }
        BUILTIN_SKILL2.forEach { register(it, VoiceCommand(VoiceCommandKind.SKILL2), false, 100) }
        BUILTIN_SCROLL.forEach { register(it, VoiceCommand(VoiceCommandKind.SCROLL), false, 100) }
        BUILTIN_RESET.forEach { register(it, VoiceCommand(VoiceCommandKind.RESET), false, 100) }

        // 4. All summon aliases, structured beasts, custom summons & per-summon overrides (all -> fixed 15s!).
        for (a in book.summonAliases) {
            register(a, VoiceCommand(VoiceCommandKind.SUMMON), a == "蜃", 80)
        }
        for (sm in book.summons(customSummons)) {
            val pri = if (sm.custom) 175 else 80
            register(sm.name, VoiceCommand(VoiceCommandKind.SUMMON), sm.name.length == 1, pri)
            if (sm.name.length == 1) {
                register("交${sm.name}", VoiceCommand(VoiceCommandKind.SUMMON), false, pri)
                register("对面${sm.name}", VoiceCommand(VoiceCommandKind.SUMMON), false, pri)
            }
            for (a in sm.aliases) {
                register(a, VoiceCommand(VoiceCommandKind.SUMMON), a.length == 1 && sm.custom, pri)
            }
            SUMMON_ACOUSTIC_ALIASES[sm.name]?.forEach { ea ->
                register(ea, VoiceCommand(VoiceCommandKind.SUMMON), ea.length == 1, 65)
            }
        }
        for (ov in summonOverrides.values) {
            ov.aliases.forEach { register(it, VoiceCommand(VoiceCommandKind.SUMMON), true, 175) }
        }

        // 5. All 54 official Lv.30 scrolls + user custom scroll aliases.
        for (sc in book.scrolls()) {
            val cmd = VoiceCommand(VoiceCommandKind.SCROLL_NAMED, scrollName = sc.shortName)
            val ov = scrollOverrides[sc.shortName]
            if (ov != null) {
                ov.aliases.forEach { register(it, cmd, true, 170) }
            }
            val cleanShort = sc.shortName.replace("·", "")
            val cleanFull = sc.name.replace("·", "")
            register(cleanFull, cmd, false, 60)
            register(cleanShort, cmd, false, 70)
            for (a in sc.aliases) {
                val ca = a.replace("·", "")
                if (ca.length >= 2) {
                    register(ca, cmd, false, 70)
                } else if (ca.length == 1) {
                    register(ca, cmd, true, 70)
                    register("交$ca", cmd, false, 70)
                    register("对面$ca", cmd, false, 70)
                }
            }
            SCROLL_ACOUSTIC_ALIASES[sc.shortName]?.forEach { ea ->
                register(ea, cmd, ea.length == 1, 65)
            }
        }

        multiRules.sortWith(compareByDescending<FuzzyRule> { it.syls.size }.thenByDescending { it.priority })
        singleRules.sortByDescending { it.priority }
    }

    /**
     * Incrementally scans streaming ASR transcript from [consumedChars], returning matched
     * commands and the advanced cursor. Single-syllable user triggers ("1", "2") only fire
     * at [isEndpoint] for short standalone utterances (<= 2 syllables).
     */
    fun scanStream(fullText: String, consumedChars: Int, isEndpoint: Boolean): Pair<List<StreamVoiceHit>, Int> = synchronized(lock) {
        val start = consumedChars.coerceIn(0, fullText.length)
        val tail = fullText.substring(start)
        val (syls, endChar) = book.toFuzzySyllablesWithSpans(tail)
        var nextConsumed = start
        if (syls.isEmpty()) return@synchronized emptyList<StreamVoiceHit>() to nextConsumed

        val hits = ArrayList<StreamVoiceHit>()
        val softSyls = syls.map { SkillBook.dialectSoftSyllable(it) }
        var pos = 0
        while (pos < syls.size) {
            var matched: FuzzyRule? = null
            for (r in multiRules) {
                if (r.syls.size > syls.size - pos) continue
                if (matchesAt(syls, pos, r.syls)) {
                    matched = r
                    break
                }
            }
            if (matched == null && isEndpoint) {
                for (r in multiRules) {
                    if (r.priority < 70 || r.syls.size > syls.size - pos) continue
                    if (matchesSoftAt(syls, softSyls, pos, r.syls, r.softSyls)) {
                        matched = r
                        break
                    }
                }
            }
            if (matched != null) {
                val endIdx = pos + matched.syls.size - 1
                val startC = if (pos > 0) endChar[pos - 1] else 0
                val endC = endChar[endIdx]
                val spoken = tail.substring(startC, endC).trim()
                hits += StreamVoiceHit(matched.cmd, spoken)
                nextConsumed = start + endC
                pos = endIdx + 1
            } else {
                pos++
            }
        }

        if (isEndpoint && hits.isEmpty() && start == 0 && singleRules.isNotEmpty()) {
            val candidates = when (syls.size) {
                1 -> syls
                2 -> when {
                    syls[0] in SINGLE_FILLERS -> listOf(syls[1])
                    syls[1] in SINGLE_FILLERS -> listOf(syls[0])
                    else -> emptyList()
                }
                else -> emptyList()
            }
            for (s in candidates) {
                val rule = singleRules.firstOrNull { it.syls[0] == s }
                if (rule != null) {
                    hits += StreamVoiceHit(rule.cmd, fullText.trim())
                    nextConsumed = fullText.length
                    return@synchronized hits to nextConsumed
                }
            }
        }
        hits to nextConsumed
    }

    private fun matchesSoftAt(
        hay: List<String>,
        haySoft: List<String>,
        pos: Int,
        needle: List<String>,
        needleSoft: List<String>,
    ): Boolean {
        val len = needle.size
        if (len < 2 || pos + len > hay.size) return false
        var softDiffs = 0
        val maxDiffs = if (len >= 4) 2 else 1
        for (i in 0 until len) {
            if (hay[pos + i] == needle[i]) continue
            if (haySoft[pos + i] != needleSoft[i]) return false
            softDiffs++
            if (softDiffs > maxDiffs) return false
        }
        return softDiffs > 0
    }

    private fun matchesAt(hay: List<String>, pos: Int, needle: List<String>): Boolean {
        for (i in needle.indices) {
            if (hay[pos + i] != needle[i]) return false
        }
        return true
    }

    private fun extractSkillPhrases(skillName: String): List<String> {
        val clean = skillName.trim()
        if (clean.isEmpty() || clean == "一技能" || clean == "二技能") return emptyList()
        val out = ArrayList<String>()
        val parts = clean.split('·', '•', '/', '：', ':').map { it.trim() }.filter { it.length in 2..6 }
        if (parts.isNotEmpty()) {
            val tail = parts.last()
            if (tail !in GENERIC_ELEMENTS) out += tail
        }
        if (clean.length in 2..5 && clean !in out) out += clean
        return out
    }

    companion object {
        private val BUILTIN_SKILL1 = listOf("一技能", "技能一", "交一技能", "对面一技能", "放一技能", "一技")
        private val BUILTIN_SKILL2 = listOf("二技能", "技能二", "交二技能", "对面二技能", "放二技能", "两技能", "二技")
        private val BUILTIN_SCROLL = listOf("秘卷", "密卷", "交秘卷", "交密卷", "对面秘卷", "放秘卷", "秘转", "秘诀", "秘传")
        private val BUILTIN_RESET = listOf("重置副计时", "重置计时", "清空计时", "清空副计时")
        private val GENERIC_ELEMENTS = setOf("火遁", "水遁", "风遁", "雷遁", "土遁", "木遁", "冰遁", "溶遁", "沸遁", "尘遁", "仙法", "忍法", "禁术", "秘术", "通灵术")
        private val SINGLE_FILLERS = setOf("en", "a", "o", "le", "ba", "ha", "jiao", "fang", "kai", "ta", "ge", "you", "la")
        private val SCROLL_ACOUSTIC_ALIASES = mapOf(
            "霸体" to listOf("霸气", "大题", "大体", "巴特", "怕体", "发体", "八踢", "话体", "话题", "把地", "巴蒂", "八第", "八台", "把题", "阴语上面", "英语上面", "阴愈上面", "阴语商面"),
            "气旋" to listOf("气权", "气选", "器选", "戏选", "气轩"),
            "解术·散" to listOf("散", "解术散", "结束散", "解说散", "接数散", "开撒", "放撒", "对面撒", "撒了", "散了", "开沙"),
            "解术·复" to listOf("复", "解术复", "结束复", "交复", "对面复", "交负", "开复"),
            "查克拉" to listOf("炸克拉", "扎克拉", "差克拉", "卡克拉"),
            "冻雪" to listOf("动学", "东雪", "通雪"),
            "扦插" to listOf("迁拆", "前叉", "潜插", "先查", "检查"),
            "地动" to listOf("体动", "递动", "地洞"),
            "雷电击" to listOf("来电击", "雷电", "雷电机"),
            "风杀阵" to listOf("封沙", "风沙", "分杀"),
            "裂炎弹" to listOf("烈言谈", "裂炎谈", "烈焰弹", "猎言谈"),
            "豪炎矢" to listOf("豪言时", "豪言事", "豪炎石", "豪眼史", "豪岩史"),
            "雾隐之术" to listOf("无影", "物引", "护饮"),
            "宇智波反弹" to listOf("反谈", "防弹", "饭弹"),
            "忍体术·御" to listOf("放反", "方反"),
            "除魔" to listOf("出魔", "初魔"),
            "神威" to listOf("身位", "深微"),
            "压害" to listOf("压海", "亚海"),
            "雷云" to listOf("来云", "雷运"),
            "地走" to listOf("低走", "地咒"),
        )
        private val SUMMON_ACOUSTIC_ALIASES = mapOf(
            "通灵" to listOf("同龄", "统领", "铜铃", "通令", "痛灵", "通领", "通淋"),
            "熊猫" to listOf("胸毛", "兄猫", "雄猫", "忍熊"),
            "螃蟹" to listOf("唐蟹", "旁蟹", "庞蟹", "胖蟹", "盘蟹", "螃谢", "棒蟹"),
            "猿魔" to listOf("圆魔", "原魔", "元魔", "园魔", "远魔", "猴子", "老猴子"),
            "二尾" to listOf("二位", "耳位", "又旅", "猫又"),
            "梦貘" to listOf("梦魔", "梦莫", "梦末", "猛魔"),
            "蜃" to listOf("贝壳", "大贝壳", "慎", "甚", "肾"),
            "蛞蝓" to listOf("阔鱼", "括鱼", "扩鱼", "活鱼", "过鱼", "蜗牛", "奶妈"),
            "万蛇" to listOf("完蛇", "晚蛇", "玩蛇", "万设"),
            "乌鸦" to listOf("无压", "屋雅", "乌雅"),
            "蛤蟆仙人" to listOf("哈马仙人", "蛤妈仙人", "二仙"),
            "镰鼬" to listOf("连又", "联友", "连游", "镰刀鼬"),
            "山椒鱼" to listOf("山交鱼", "三椒鱼", "山胶鱼"),
            "鲛鲨" to listOf("交杀", "教杀", "鲨鱼"),
            "守鹤" to listOf("手鹤", "首鹤", "收鹤", "一尾"),
            "辛牙" to listOf("新牙", "心牙", "星牙"),
            "忍犬" to listOf("人犬", "任犬", "帕克"),
            "忍龟" to listOf("人龟", "任龟", "乌龟"),
            "变色龙" to listOf("变色隆", "变射龙"),
            "威装须佐" to listOf("微装", "威装", "须佐通灵"),
            "怒鬼" to listOf("努鬼", "路鬼"),
            "外道魔像" to listOf("外道", "魔像"),
            "九喇嘛" to listOf("九拉马", "九尾通灵"),
        )
    }
}
