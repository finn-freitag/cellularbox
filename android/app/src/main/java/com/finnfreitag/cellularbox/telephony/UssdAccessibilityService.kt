package com.finnfreitag.cellularbox.telephony

import android.accessibilityservice.AccessibilityService
import android.view.accessibility.AccessibilityEvent
import android.view.accessibility.AccessibilityNodeInfo

/**
 * Scoped strictly to active USSD balance queries on Android 6.0–7.1 (API 23–25):
 * ignores all events unless `UssdRunner.isLegacyUssdPending()` is true.
 */
class UssdAccessibilityService : AccessibilityService() {

    private val phonePackages = setOf(
        "com.android.phone",
        "com.google.android.dialer",
        "com.samsung.android.incallui",
        "com.android.server.telecom"
    )

    private val dismissLabels = setOf(
        "ok", "cancel", "dismiss", "close", "abbrechen", "schließen", "fertig"
    )

    override fun onAccessibilityEvent(event: AccessibilityEvent?) {
        if (event == null || !UssdRunner.isLegacyUssdPending()) return
        val pkg = event.packageName?.toString() ?: ""
        val cls = event.className?.toString() ?: ""
        if (pkg !in phonePackages && !cls.contains("AlertDialog", ignoreCase = true) && !cls.contains("Dialog", ignoreCase = true)) {
            return
        }

        val root = rootInActiveWindow ?: event.source ?: return
        val texts = mutableListOf<String>()
        val buttons = mutableListOf<AccessibilityNodeInfo>()
        collectNodes(root, texts, buttons)

        // Filter out loading spinner messages like "USSD code running..." / "USSD-Code wird ausgeführt..."
        val meaningful = texts.filter { line ->
            val low = line.lowercase()
            low !in dismissLabels &&
                !low.contains("ussd code running") &&
                !low.contains("running") &&
                !low.contains("wird ausgeführt") &&
                !low.contains("bitte warten")
        }

        if (meaningful.isEmpty()) return

        val joined = meaningful.joinToString("\n").trim()
        // Dismiss the system USSD popup dialog automatically
        var clicked = false
        for (btn in buttons) {
            val label = btn.text?.toString()?.trim()?.lowercase() ?: ""
            if (label in dismissLabels || buttons.size == 1) {
                clicked = btn.performAction(AccessibilityNodeInfo.ACTION_CLICK)
                if (clicked) break
            }
        }
        if (!clicked) {
            performGlobalAction(GLOBAL_ACTION_BACK)
        }

        UssdRunner.completeLegacyUssd(joined)
    }

    private fun collectNodes(
        node: AccessibilityNodeInfo?,
        texts: MutableList<String>,
        buttons: MutableList<AccessibilityNodeInfo>
    ) {
        if (node == null) return
        val cls = node.className?.toString() ?: ""
        val txt = node.text?.toString()?.trim() ?: ""
        if (node.isClickable && (cls.contains("Button", ignoreCase = true) || txt.lowercase() in dismissLabels)) {
            buttons.add(node)
        } else if (txt.isNotEmpty() && !cls.contains("EditText", ignoreCase = true)) {
            texts.add(txt)
        }
        for (i in 0 until node.childCount) {
            collectNodes(node.getChild(i), texts, buttons)
        }
    }

    override fun onInterrupt() = Unit
}
