package org.wayfinder.remote.p0.ui.v1

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.sp

// docs/android-ui/tokens.json. Keep paired content and container colors in the same palette.
@Immutable
internal data class WfV1Palette(
    val background: Color, val surface: Color, val raised: Color, val ink: Color, val sub: Color,
    val muted: Color, val line: Color, val brand: Color, val brandText: Color, val onBrand: Color,
    val tint: Color, val ok: Color, val okBg: Color, val warn: Color, val warnBg: Color,
    val bad: Color, val badBg: Color, val neutral: Color, val neutralBg: Color,
    val heroA: Color, val heroB: Color, val heroInk: Color, val heroDot: Color,
)

private val light = WfV1Palette(
    background = Color(0xfff3f5f8), surface = Color(0xfffbfcfe), raised = Color(0xffffffff),
    ink = Color(0xff14171c), sub = Color(0xff3e4654), muted = Color(0xff586475),
    line = Color(0xffd8dee6), brand = Color(0xff2563eb), brandText = Color(0xff1e40af),
    onBrand = Color(0xffffffff), tint = Color(0xffe7eefe), ok = Color(0xff116b35),
    okBg = Color(0xffe3f5e9), warn = Color(0xff895004), warnBg = Color(0xfffdf0dc),
    bad = Color(0xffb91c1c), badBg = Color(0xfffde7e7), neutral = Color(0xff505a68),
    neutralBg = Color(0xffeef0f3), heroA = Color(0xff1846bd), heroB = Color(0xff245fdc),
    heroInk = Color(0xffffffff), heroDot = Color(0xff8bffd5),
)

private val dark = WfV1Palette(
    background = Color(0xff101318), surface = Color(0xff1a1e26), raised = Color(0xff232833),
    ink = Color(0xffe8ebf1), sub = Color(0xffb4bcc8), muted = Color(0xffa2adc0),
    line = Color(0xff323844), brand = Color(0xff5b8def), brandText = Color(0xffc5d6fb),
    onBrand = Color(0xff101318), tint = Color(0xff1e2a44), ok = Color(0xff4ade80),
    okBg = Color(0xff12301f), warn = Color(0xfffbbf24), warnBg = Color(0xff3a2a0c),
    bad = Color(0xffff8888), badBg = Color(0xff3b1414), neutral = Color(0xffb4bcc8),
    neutralBg = Color(0xff232833), heroA = Color(0xff15347d), heroB = Color(0xff1d4db9),
    heroInk = Color(0xffffffff), heroDot = Color(0xff8bffd5),
)

internal val LocalWfV1Palette = staticCompositionLocalOf { light }
internal fun wfV1Palette(isDark: Boolean) = if (isDark) dark else light
internal enum class WfV1Appearance { SYSTEM, LIGHT, DARK }

@Immutable
internal data class WfV1Colors(val foreground: Color, val background: Color)

@Immutable
internal data class WfV1HeroColors(val start: Color, val end: Color, val content: Color, val dot: Color?)

/** A stale card loses both the blue gradient and any current-status indicator. */
internal fun WfV1Palette.heroColors(stale: Boolean) =
    if (stale) WfV1HeroColors(neutralBg, neutralBg, neutral, null)
    else WfV1HeroColors(heroA, heroB, heroInk, heroDot)

internal fun WfV1Palette.statusColors(evidence: WfV1Evidence) = when (evidence) {
    WfV1Evidence.VERIFIED, WfV1Evidence.AVAILABLE, WfV1Evidence.REFRESHED -> WfV1Colors(ok, okBg)
    WfV1Evidence.BLOCKED, WfV1Evidence.UNAVAILABLE, WfV1Evidence.REFRESH_FAILED -> WfV1Colors(bad, badBg)
    WfV1Evidence.PAUSED, WfV1Evidence.GUARD_ONLY -> WfV1Colors(warn, warnBg)
    WfV1Evidence.UNVERIFIED, WfV1Evidence.EXIT_UNVERIFIED,
    WfV1Evidence.REFRESHED_EARLIER, WfV1Evidence.UNKNOWN -> WfV1Colors(neutral, neutralBg)
}

internal object WfV1Type {
    private fun style(size: Int, height: Int, weight: FontWeight) = TextStyle(
        fontFamily = FontFamily.SansSerif,
        fontSize = size.sp,
        lineHeight = height.sp,
        fontWeight = weight,
        fontFeatureSettings = "tnum",
    )

    val hero = style(28, 36, FontWeight.Bold)
    val page = style(24, 32, FontWeight.Bold)
    val title = style(20, 28, FontWeight.SemiBold)
    val section = style(16, 24, FontWeight.SemiBold)
    val body = style(16, 24, FontWeight.Normal)
    val row = style(16, 24, FontWeight.SemiBold)
    val action = style(14, 20, FontWeight.SemiBold)
    val note = style(14, 20, FontWeight.Normal)
    val caption = style(12, 16, FontWeight.Medium)
    val metric = style(22, 28, FontWeight.SemiBold)

    val typography = Typography(
        displayLarge = hero, displayMedium = page, displaySmall = metric,
        headlineLarge = hero, headlineMedium = page, headlineSmall = metric,
        titleLarge = title, titleMedium = section, titleSmall = row,
        bodyLarge = body, bodyMedium = note, bodySmall = note,
        labelLarge = action, labelMedium = caption, labelSmall = caption,
    )
}

private fun materialColors(isDark: Boolean): ColorScheme {
    val p = wfV1Palette(isDark)
    val inverse = wfV1Palette(!isDark)
    val base = if (isDark) darkColorScheme() else lightColorScheme()
    return base.copy(
        primary = p.brand, onPrimary = p.onBrand,
        primaryContainer = p.tint, onPrimaryContainer = p.brandText,
        secondary = p.brandText, onSecondary = p.background,
        secondaryContainer = p.tint, onSecondaryContainer = p.brandText,
        tertiary = p.brandText, onTertiary = p.background,
        tertiaryContainer = p.tint, onTertiaryContainer = p.brandText,
        error = p.bad, onError = p.onBrand,
        errorContainer = p.badBg, onErrorContainer = p.bad,
        background = p.background, onBackground = p.ink,
        surface = p.surface, onSurface = p.ink,
        surfaceVariant = p.raised, onSurfaceVariant = p.sub,
        surfaceTint = Color.Transparent,
        surfaceDim = p.background, surfaceBright = p.raised,
        surfaceContainerLowest = p.background, surfaceContainerLow = p.surface,
        surfaceContainer = p.surface, surfaceContainerHigh = p.raised, surfaceContainerHighest = p.raised,
        // Control boundaries need greater contrast than decorative separators.
        outline = p.muted, outlineVariant = p.line,
        inverseSurface = inverse.surface, inverseOnSurface = inverse.ink, inversePrimary = inverse.brandText,
        primaryFixed = light.tint, primaryFixedDim = light.neutralBg,
        onPrimaryFixed = light.ink, onPrimaryFixedVariant = light.brandText,
        secondaryFixed = light.tint, secondaryFixedDim = light.neutralBg,
        onSecondaryFixed = light.ink, onSecondaryFixedVariant = light.brandText,
        tertiaryFixed = light.tint, tertiaryFixedDim = light.neutralBg,
        onTertiaryFixed = light.ink, onTertiaryFixedVariant = light.brandText,
    )
}

private val lightColors by lazy { materialColors(false) }
private val darkColors by lazy { materialColors(true) }
internal fun wfV1ColorScheme(isDark: Boolean) = if (isDark) darkColors else lightColors

@Composable
internal fun WfV1Theme(
    mode: WfV1Appearance = WfV1Appearance.SYSTEM,
    reduceMotion: Boolean = false,
    content: @Composable () -> Unit,
) {
    val isDark = when (mode) {
        WfV1Appearance.SYSTEM -> isSystemInDarkTheme()
        WfV1Appearance.LIGHT -> false
        WfV1Appearance.DARK -> true
    }
    val p = wfV1Palette(isDark)
    val motion = wfV1Motion(reduceMotion || LocalWfV1MotionPreference.current?.reduced == true)
    CompositionLocalProvider(
        LocalWfV1Palette provides p,
        LocalContentColor provides p.ink,
        LocalWfV1Motion provides motion,
    ) {
        MaterialTheme(
            colorScheme = wfV1ColorScheme(isDark),
            typography = WfV1Type.typography,
            shapes = WfV1Radius.shapes,
            content = { WfReviewHost(content) },
        )
    }
}
