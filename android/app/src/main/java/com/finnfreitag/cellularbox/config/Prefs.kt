package com.finnfreitag.cellularbox.config

import android.content.Context

class Prefs(context: Context) {
    private val sp = context.applicationContext.getSharedPreferences("cellularbox_prefs", Context.MODE_PRIVATE)

    var dashboardUrl: String
        get() = sp.getString("dashboard_url", "")?.trim()?.trimEnd('/') ?: ""
        set(value) = sp.edit().putString("dashboard_url", value.trim().trimEnd('/')).apply()

    var phoneToken: String
        get() = sp.getString("phone_token", "")?.trim() ?: ""
        set(value) = sp.edit().putString("phone_token", value.trim()).apply()

    var phoneNumberOverride: String
        get() = sp.getString("phone_number_override", "")?.trim() ?: ""
        set(value) = sp.edit().putString("phone_number_override", value.trim()).apply()

    var subscriptionId: Int
        get() = sp.getInt("subscription_id", -1)
        set(value) = sp.edit().putInt("subscription_id", value).apply()

    var serviceEnabled: Boolean
        get() = sp.getBoolean("service_enabled", false)
        set(value) = sp.edit().putBoolean("service_enabled", value).apply()

    var lastSeenMmsId: Long
        get() = sp.getLong("last_seen_mms_id", -1L)
        set(value) = sp.edit().putLong("last_seen_mms_id", value).apply()

    fun isConfigured(): Boolean = dashboardUrl.isNotBlank() && phoneToken.isNotBlank()
}
