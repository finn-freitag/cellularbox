package com.finnfreitag.cellularbox.telephony

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.telephony.TelephonyManager
import androidx.core.content.ContextCompat
import com.finnfreitag.cellularbox.GatewayState
import com.finnfreitag.cellularbox.config.Prefs

/**
 * Runs USSD prepaid balance codes:
 * - Android 8.0+ (API 26+): native silent `TelephonyManager.sendUssdRequest`.
 * - Android 6.0–7.1 (API 23–25): dials USSD via `Intent.ACTION_CALL` and captures + auto-dismisses
 *   the system USSD response dialog via `UssdAccessibilityService`.
 */
object UssdRunner {

    private class PendingLegacyUssd(
        val requestId: String,
        val expiresAtMs: Long,
        val onDone: (raw: String, error: String) -> Unit
    )

    private val mainHandler = Handler(Looper.getMainLooper())

    @Volatile
    private var pendingLegacy: PendingLegacyUssd? = null

    fun isLegacyUssdPending(): Boolean {
        val p = pendingLegacy ?: return false
        return System.currentTimeMillis() < p.expiresAtMs
    }

    @Synchronized
    fun completeLegacyUssd(capturedText: String) {
        val p = pendingLegacy ?: return
        pendingLegacy = null
        GatewayState.log("USSD response: ${capturedText.replace('\n', ' ')}")
        p.onDone(capturedText, "")
    }

    fun isAccessibilityEnabled(context: Context): Boolean {
        val expected = "${context.packageName}/${UssdAccessibilityService::class.java.canonicalName}"
        val shortExpected = "${context.packageName}/.telephony.UssdAccessibilityService"
        val enabled = Settings.Secure.getString(
            context.contentResolver,
            Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES
        ) ?: return false
        return enabled.split(':').any {
            it.equals(expected, ignoreCase = true) || it.equals(shortExpected, ignoreCase = true)
        }
    }

    @SuppressLint("MissingPermission")
    fun execute(
        context: Context,
        prefs: Prefs,
        requestId: String,
        ussdCode: String,
        onDone: (raw: String, error: String) -> Unit
    ) {
        val hasCall = ContextCompat.checkSelfPermission(
            context, Manifest.permission.CALL_PHONE
        ) == PackageManager.PERMISSION_GRANTED
        if (!hasCall) {
            onDone("", "CALL_PHONE permission not granted on Android device")
            return
        }

        val code = ussdCode.trim()
        if (code.isEmpty()) {
            onDone("", "Empty USSD code")
            return
        }

        GatewayState.log("Running USSD $code…")

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            try {
                var tm = context.getSystemService(Context.TELEPHONY_SERVICE) as TelephonyManager
                if (prefs.subscriptionId > 0) {
                    tm = tm.createForSubscriptionId(prefs.subscriptionId)
                }
                tm.sendUssdRequest(
                    code,
                    object : TelephonyManager.UssdResponseCallback() {
                        override fun onReceiveUssdResponse(
                            telephonyManager: TelephonyManager,
                            request: String,
                            response: CharSequence
                        ) {
                            val text = response.toString().trim()
                            GatewayState.log("USSD response: ${text.replace('\n', ' ')}")
                            onDone(text, "")
                        }

                        override fun onReceiveUssdResponseFailed(
                            telephonyManager: TelephonyManager,
                            request: String,
                            failureCode: Int
                        ) {
                            val msg = "Carrier USSD request failed (code $failureCode)"
                            GatewayState.log(msg)
                            onDone("", msg)
                        }
                    },
                    mainHandler
                )
            } catch (e: Exception) {
                onDone("", "USSD error: ${e.message}")
            }
            return
        }

        // Android 6.0 - 7.1 (API 23 - 25) path: dial USSD + capture dialog via UssdAccessibilityService
        if (!isAccessibilityEnabled(context)) {
            onDone(
                "",
                "On Android 6.0–7.1, enable 'CellularBox USSD Balance Reader' in Accessibility Settings to capture USSD popups"
            )
            return
        }

        val entry = PendingLegacyUssd(
            requestId = requestId,
            expiresAtMs = System.currentTimeMillis() + 22_000L,
            onDone = onDone
        )
        pendingLegacy = entry

        mainHandler.postDelayed({
            synchronized(this) {
                if (pendingLegacy === entry) {
                    pendingLegacy = null
                    onDone("", "Timed out waiting for Android 6/7 USSD dialog")
                }
            }
        }, 22_000L)

        try {
            val dialIntent = Intent(Intent.ACTION_CALL, Uri.parse("tel:" + Uri.encode(code))).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            context.startActivity(dialIntent)
        } catch (e: Exception) {
            pendingLegacy = null
            onDone("", "Failed to dial USSD: ${e.message}")
        }
    }
}
