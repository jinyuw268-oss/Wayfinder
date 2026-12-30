package org.wayfinder.remote.p0

import java.time.Instant

private val versionLabel = Regex("[A-Za-z0-9.+-]{1,64}")

/** Export builds only the small allow-list from verified, typed UI state.
 * Never take connection settings, aliases, arbitrary exceptions, snapshot
 * values, headers, claims, secrets or device identifiers as input.
 */
internal fun diagnosticJson(version:String,panel:P0StatusPanel,now:Instant):String {
    val cleanVersion = version.takeIf(versionLabel::matches) ?: "unknown"
    val (stage,connection,code) = when(panel.connection){
        P0ReadPhase.NO_SESSION -> Triple("sign-in","closed","not-signed-in")
        P0ReadPhase.READY -> Triple("connect","awaiting-verification","none")
        P0ReadPhase.READING -> Triple("verification","connecting","in-progress")
        P0ReadPhase.READ_COMPLETE -> Triple("snapshot","closed-after-read","none")
        P0ReadPhase.INTERRUPTED -> Triple("transport","unverified","management-unreachable")
        P0ReadPhase.RECHECK -> Triple("verification","unverified","verification-failed")
        P0ReadPhase.READ_AGAIN -> Triple("resume","unverified","reauthentication-required")
        P0ReadPhase.CONFIG_CHANGED -> Triple("configuration","closed","configuration-changed")
    }
    // Never make the last value look current after disconnect or failed proof.
    val protection = "unknown"
    return """
        {
          "version": "$cleanVersion",
          "stage": "$stage",
          "atUtc": "$now",
          "errorCode": "$code",
          "connection": "$connection",
          "protection": "$protection"
        }
    """.trimIndent()+"\n"
}
