package com.finnfreitag.cellularbox.telephony

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.os.BatteryManager
import android.os.Build
import android.telephony.CellInfoCdma
import android.telephony.CellInfoGsm
import android.telephony.CellInfoLte
import android.telephony.CellInfoWcdma
import android.telephony.SmsManager
import android.telephony.SubscriptionManager
import android.telephony.TelephonyManager
import androidx.core.content.ContextCompat
import com.finnfreitag.cellularbox.config.Prefs

object SimHelper {

    data class SimSlotInfo(
        val subscriptionId: Int,
        val slotIndex: Int,
        val carrierName: String,
        val phoneNumber: String
    ) {
        fun label(): String {
            val num = if (phoneNumber.isNotBlank()) " ($phoneNumber)" else ""
            val carrier = carrierName.ifBlank { "Carrier" }
            return if (subscriptionId == -1) {
                "Default SIM · $carrier$num"
            } else {
                "SIM ${slotIndex + 1} · $carrier$num"
            }
        }
    }

    data class TelemetrySnapshot(
        val phoneNumber: String,
        val carrier: String,
        val deviceModel: String,
        val androidVersion: String,
        val simSlot: Int,
        val batteryPct: Int,
        val signalDbm: Int
    )

    fun hasPhoneStatePerm(context: Context): Boolean {
        val readState = ContextCompat.checkSelfPermission(
            context, Manifest.permission.READ_PHONE_STATE
        ) == PackageManager.PERMISSION_GRANTED
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val readNum = ContextCompat.checkSelfPermission(
                context, Manifest.permission.READ_PHONE_NUMBERS
            ) == PackageManager.PERMISSION_GRANTED
            return readState || readNum
        }
        return readState
    }

    @SuppressLint("MissingPermission", "HardwareIds")
    fun listSimSlots(context: Context): List<SimSlotInfo> {
        val tm = context.getSystemService(Context.TELEPHONY_SERVICE) as? TelephonyManager
        val fallbackCarrier = tm?.networkOperatorName ?: tm?.simOperatorName ?: ""
        var fallbackNum = ""
        if (hasPhoneStatePerm(context)) {
            try {
                fallbackNum = tm?.line1Number?.trim() ?: ""
            } catch (_: SecurityException) {
            }
        }

        val out = mutableListOf<SimSlotInfo>()
        if (hasPhoneStatePerm(context)) {
            try {
                val sm = context.getSystemService(Context.TELEPHONY_SUBSCRIPTION_SERVICE) as? SubscriptionManager
                val subs = sm?.activeSubscriptionInfoList
                if (!subs.isNullOrEmpty()) {
                    for (sub in subs) {
                        val num = (sub.number?.takeIf { it.isNotBlank() } ?: fallbackNum).trim()
                        out.add(
                            SimSlotInfo(
                                subscriptionId = sub.subscriptionId,
                                slotIndex = sub.simSlotIndex,
                                carrierName = sub.carrierName?.toString() ?: fallbackCarrier,
                                phoneNumber = num
                            )
                        )
                    }
                }
            } catch (_: Exception) {
            }
        }

        if (out.isEmpty()) {
            out.add(
                SimSlotInfo(
                    subscriptionId = -1,
                    slotIndex = 0,
                    carrierName = fallbackCarrier,
                    phoneNumber = fallbackNum
                )
            )
        }
        return out
    }

    fun getSmsManager(context: Context, subscriptionId: Int): SmsManager {
        if (subscriptionId > 0) {
            return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                context.getSystemService(SmsManager::class.java).createForSubscriptionId(subscriptionId)
            } else {
                @Suppress("DEPRECATION")
                SmsManager.getSmsManagerForSubscriptionId(subscriptionId)
            }
        }
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            context.getSystemService(SmsManager::class.java)
        } else {
            @Suppress("DEPRECATION")
            SmsManager.getDefault()
        }
    }

    @SuppressLint("MissingPermission")
    fun collectTelemetry(context: Context, prefs: Prefs): TelemetrySnapshot {
        val slots = listSimSlots(context)
        val chosen = slots.firstOrNull { it.subscriptionId == prefs.subscriptionId } ?: slots.first()
        val effectivePhone = prefs.phoneNumberOverride.ifBlank { chosen.phoneNumber }
        val model = "${Build.MANUFACTURER} ${Build.MODEL}".trim()
        val androidVer = "${Build.VERSION.RELEASE} (API ${Build.VERSION.SDK_INT})"

        return TelemetrySnapshot(
            phoneNumber = effectivePhone,
            carrier = chosen.carrierName,
            deviceModel = model,
            androidVersion = androidVer,
            simSlot = chosen.slotIndex,
            batteryPct = readBatteryPercent(context),
            signalDbm = readSignalDbm(context)
        )
    }

    private fun readBatteryPercent(context: Context): Int {
        return try {
            val bm = context.registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
            val level = bm?.getIntExtra(BatteryManager.EXTRA_LEVEL, -1) ?: -1
            val scale = bm?.getIntExtra(BatteryManager.EXTRA_SCALE, -1) ?: -1
            if (level >= 0 && scale > 0) (level * 100) / scale else -1
        } catch (_: Exception) {
            -1
        }
    }

    @SuppressLint("MissingPermission")
    private fun readSignalDbm(context: Context): Int {
        return try {
            val tm = context.getSystemService(Context.TELEPHONY_SERVICE) as? TelephonyManager ?: return 0
            val cells = tm.allCellInfo ?: return 0
            for (c in cells) {
                if (!c.isRegistered) continue
                when (c) {
                    is CellInfoLte -> return c.cellSignalStrength.dbm
                    is CellInfoWcdma -> return c.cellSignalStrength.dbm
                    is CellInfoGsm -> return c.cellSignalStrength.dbm
                    is CellInfoCdma -> return c.cellSignalStrength.dbm
                }
            }
            0
        } catch (_: Exception) {
            0
        }
    }
}
