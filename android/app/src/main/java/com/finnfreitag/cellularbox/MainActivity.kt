package com.finnfreitag.cellularbox

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.PowerManager
import android.provider.Settings
import android.view.View
import android.widget.AdapterView
import android.widget.ArrayAdapter
import android.widget.Button
import android.widget.Spinner
import android.widget.TextView
import android.widget.Toast
import androidx.appcompat.app.AppCompatActivity
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat
import com.finnfreitag.cellularbox.config.Prefs
import com.finnfreitag.cellularbox.service.GatewayService
import com.finnfreitag.cellularbox.telephony.SimHelper
import com.finnfreitag.cellularbox.telephony.UssdRunner
import com.google.android.material.textfield.TextInputEditText

class MainActivity : AppCompatActivity(), GatewayState.Listener {

    private lateinit var prefs: Prefs
    private lateinit var tvStatusBadge: TextView
    private lateinit var tvSimSummary: TextView
    private lateinit var tvPermStatus: TextView
    private lateinit var tvLog: TextView
    private lateinit var etDashboardUrl: TextInputEditText
    private lateinit var etPhoneToken: TextInputEditText
    private lateinit var etPhoneNumber: TextInputEditText
    private lateinit var spinnerSim: Spinner
    private lateinit var btnToggleService: Button
    private lateinit var btnPermissions: Button
    private lateinit var btnBatteryOpt: Button
    private lateinit var btnUssdAccessibility: Button

    private var simSlots: List<SimHelper.SimSlotInfo> = emptyList()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)
        prefs = Prefs(this)

        tvStatusBadge = findViewById(R.id.tvStatusBadge)
        tvSimSummary = findViewById(R.id.tvSimSummary)
        tvPermStatus = findViewById(R.id.tvPermStatus)
        tvLog = findViewById(R.id.tvLog)
        etDashboardUrl = findViewById(R.id.etDashboardUrl)
        etPhoneToken = findViewById(R.id.etPhoneToken)
        etPhoneNumber = findViewById(R.id.etPhoneNumber)
        spinnerSim = findViewById(R.id.spinnerSim)
        btnToggleService = findViewById(R.id.btnToggleService)
        btnPermissions = findViewById(R.id.btnPermissions)
        btnBatteryOpt = findViewById(R.id.btnBatteryOpt)
        btnUssdAccessibility = findViewById(R.id.btnUssdAccessibility)

        etDashboardUrl.setText(prefs.dashboardUrl)
        etPhoneToken.setText(prefs.phoneToken)
        etPhoneNumber.setText(prefs.phoneNumberOverride)

        btnPermissions.setOnClickListener {
            requestAllGatewayPermissions()
        }

        btnBatteryOpt.setOnClickListener {
            requestIgnoreBatteryOptimizations()
        }

        btnUssdAccessibility.setOnClickListener {
            try {
                startActivity(Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS))
            } catch (_: Exception) {
                Toast.makeText(this, "Open Android Settings -> Accessibility", Toast.LENGTH_LONG).show()
            }
        }

        findViewById<Button>(R.id.btnClearLog).setOnClickListener {
            GatewayState.clearLogs()
        }

        btnToggleService.setOnClickListener {
            if (GatewayState.status == GatewayState.Status.ONLINE ||
                GatewayState.status == GatewayState.Status.CONNECTING
            ) {
                prefs.serviceEnabled = false
                GatewayService.stop(this)
            } else {
                saveInputs()
                if (!prefs.isConfigured()) {
                    Toast.makeText(this, "Enter both Dashboard URL and Phone Access Token", Toast.LENGTH_SHORT).show()
                    return@setOnClickListener
                }
                if (!prefs.dashboardUrl.startsWith("http://", true) &&
                    !prefs.dashboardUrl.startsWith("https://", true)
                ) {
                    Toast.makeText(this, "Dashboard URL must start with https:// or http://", Toast.LENGTH_SHORT).show()
                    return@setOnClickListener
                }
                if (missingPermissions().isNotEmpty()) {
                    requestAllGatewayPermissions()
                }
                prefs.serviceEnabled = true
                GatewayService.start(this)
            }
        }

        // Auto-resume service if previously enabled
        if (prefs.serviceEnabled && prefs.isConfigured() && GatewayState.status == GatewayState.Status.STOPPED) {
            GatewayService.start(this)
        }
    }

    override fun onResume() {
        super.onResume()
        GatewayState.addListener(this)
        refreshDeviceStatus()
    }

    override fun onPause() {
        GatewayState.removeListener(this)
        super.onPause()
    }

    private fun saveInputs() {
        prefs.dashboardUrl = etDashboardUrl.text?.toString() ?: ""
        prefs.phoneToken = etPhoneToken.text?.toString() ?: ""
        prefs.phoneNumberOverride = etPhoneNumber.text?.toString() ?: ""
        val idx = spinnerSim.selectedItemPosition
        if (idx in simSlots.indices) {
            prefs.subscriptionId = simSlots[idx].subscriptionId
        }
    }

    private fun refreshDeviceStatus() {
        simSlots = SimHelper.listSimSlots(this)
        val adapter = ArrayAdapter(this, android.R.layout.simple_spinner_dropdown_item, simSlots.map { it.label() })
        spinnerSim.adapter = adapter
        val curIdx = simSlots.indexOfFirst { it.subscriptionId == prefs.subscriptionId }
        if (curIdx >= 0) spinnerSim.setSelection(curIdx)

        spinnerSim.onItemSelectedListener = object : AdapterView.OnItemSelectedListener {
            override fun onItemSelected(parent: AdapterView<*>?, view: View?, position: Int, id: Long) {
                if (position in simSlots.indices) {
                    prefs.subscriptionId = simSlots[position].subscriptionId
                }
            }

            override fun onNothingSelected(parent: AdapterView<*>?) = Unit
        }

        val snap = SimHelper.collectTelemetry(this, prefs)
        val numDesc = snap.phoneNumber.ifBlank { "SIM number hidden (enter above or in dashboard)" }
        tvSimSummary.text = "${snap.deviceModel} · Android ${snap.androidVersion}\nCarrier: ${snap.carrier.ifBlank { "—" }} · Number: $numDesc"

        val missing = missingPermissions()
        val pm = getSystemService(Context.POWER_SERVICE) as? PowerManager
        val dozeExempt = pm?.isIgnoringBatteryOptimizations(packageName) == true

        val permLine = if (missing.isEmpty()) "All SMS/MMS/Phone permissions granted" else "Missing ${missing.size} permission(s)"
        val dozeLine = if (dozeExempt) "Doze battery exemption active" else "Battery optimization active (tap below to exempt)"

        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) {
            btnUssdAccessibility.visibility = View.VISIBLE
            val accOn = UssdRunner.isAccessibilityEnabled(this)
            val accLine = if (accOn) "Android 6–7 USSD dialog reader enabled" else "Optional: enable USSD dialog reader for prepaid balance"
            tvPermStatus.text = "$permLine · $dozeLine\n$accLine"
        } else {
            btnUssdAccessibility.visibility = View.GONE
            tvPermStatus.text = "$permLine · $dozeLine"
        }

        btnBatteryOpt.visibility = if (dozeExempt) View.GONE else View.VISIBLE
        btnPermissions.visibility = if (missing.isEmpty()) View.GONE else View.VISIBLE
    }

    private fun requiredPermissions(): List<String> {
        val list = mutableListOf(
            Manifest.permission.SEND_SMS,
            Manifest.permission.RECEIVE_SMS,
            Manifest.permission.READ_SMS,
            Manifest.permission.RECEIVE_MMS,
            Manifest.permission.RECEIVE_WAP_PUSH,
            Manifest.permission.READ_PHONE_STATE,
            Manifest.permission.CALL_PHONE
        )
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            list.add(Manifest.permission.READ_PHONE_NUMBERS)
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            list.add(Manifest.permission.POST_NOTIFICATIONS)
        }
        return list
    }

    private fun missingPermissions(): List<String> {
        return requiredPermissions().filter {
            ContextCompat.checkSelfPermission(this, it) != PackageManager.PERMISSION_GRANTED
        }
    }

    private fun requestAllGatewayPermissions() {
        val missing = missingPermissions()
        if (missing.isNotEmpty()) {
            ActivityCompat.requestPermissions(this, missing.toTypedArray(), REQ_PERMS)
        }
    }

    override fun onRequestPermissionsResult(
        requestCode: Int,
        permissions: Array<out String>,
        grantResults: IntArray
    ) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode == REQ_PERMS) {
            refreshDeviceStatus()
        }
    }

    @SuppressLint("BatteryLife")
    private fun requestIgnoreBatteryOptimizations() {
        val pm = getSystemService(Context.POWER_SERVICE) as? PowerManager ?: return
        if (!pm.isIgnoringBatteryOptimizations(packageName)) {
            try {
                val intent = Intent(
                    Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                    Uri.parse("package:$packageName")
                )
                startActivity(intent)
            } catch (_: Exception) {
                startActivity(Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
            }
        }
    }

    override fun onStateChanged(status: GatewayState.Status, detail: String) {
        tvStatusBadge.text = detail
        when (status) {
            GatewayState.Status.ONLINE -> {
                tvStatusBadge.setBackgroundColor(Color.parseColor("#E1F4E7"))
                tvStatusBadge.setTextColor(Color.parseColor("#16803D"))
                btnToggleService.text = "Disconnect & Stop Gateway"
            }

            GatewayState.Status.CONNECTING -> {
                tvStatusBadge.setBackgroundColor(Color.parseColor("#FCF0D9"))
                tvStatusBadge.setTextColor(Color.parseColor("#9A5B00"))
                btnToggleService.text = "Stop Gateway"
            }

            GatewayState.Status.ERROR -> {
                tvStatusBadge.setBackgroundColor(Color.parseColor("#FBE6E6"))
                tvStatusBadge.setTextColor(Color.parseColor("#C42F2F"))
                btnToggleService.text = "Connect & Start Gateway"
            }

            GatewayState.Status.STOPPED -> {
                tvStatusBadge.setBackgroundColor(Color.parseColor("#EAEEEE"))
                tvStatusBadge.setTextColor(Color.parseColor("#56635F"))
                btnToggleService.text = "Connect & Start Gateway"
            }
        }
    }

    override fun onLogUpdated(logText: String) {
        tvLog.text = logText
    }

    companion object {
        private const val REQ_PERMS = 101
    }
}
