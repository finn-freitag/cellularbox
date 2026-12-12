package com.finnfreitag.cellularbox.telephony

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.database.ContentObserver
import android.net.Uri
import android.os.Handler
import android.os.Looper
import androidx.core.content.ContextCompat
import com.finnfreitag.cellularbox.GatewayState
import com.finnfreitag.cellularbox.config.Prefs
import com.finnfreitag.cellularbox.store.OfflineQueueDb
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.MultipartBody
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody

/**
 * Monitors `content://mms-sms` and `content://mms` on Android 6.0+ so newly downloaded
 * incoming MMS messages (text + media attachments) are captured and uploaded to the dashboard.
 */
class MmsObserver(
    private val context: Context,
    private val scope: CoroutineScope,
    private val httpClient: OkHttpClient
) : ContentObserver(Handler(Looper.getMainLooper())) {

    private data class ExtractedPart(
        val filename: String,
        val contentType: String,
        val bytes: ByteArray
    )

    fun register() {
        seedInitialMaxIdIfNeeded()
        try {
            val cr = context.contentResolver
            cr.registerContentObserver(Uri.parse("content://mms-sms/"), true, this)
            cr.registerContentObserver(Uri.parse("content://mms"), true, this)
        } catch (e: Exception) {
            GatewayState.log("MMS observer warning: ${e.message}")
        }
    }

    fun unregister() {
        try {
            context.contentResolver.unregisterContentObserver(this)
        } catch (_: Exception) {
        }
    }

    override fun onChange(selfChange: Boolean) {
        super.onChange(selfChange)
        sweepNow()
    }

    fun sweepNow() {
        scope.launch(Dispatchers.IO) {
            scanAndUploadNewInboxMms()
        }
    }

    private fun hasReadSms(): Boolean {
        return ContextCompat.checkSelfPermission(
            context, Manifest.permission.READ_SMS
        ) == PackageManager.PERMISSION_GRANTED
    }

    private fun seedInitialMaxIdIfNeeded() {
        if (!hasReadSms()) return
        val prefs = Prefs(context)
        if (prefs.lastSeenMmsId >= 0L) return
        try {
            context.contentResolver.query(
                Uri.parse("content://mms"),
                arrayOf("_id"),
                null,
                null,
                "_id DESC LIMIT 1"
            )?.use { c ->
                prefs.lastSeenMmsId = if (c.moveToFirst()) c.getLong(0) else 0L
            } ?: run { prefs.lastSeenMmsId = 0L }
        } catch (_: Exception) {
            prefs.lastSeenMmsId = 0L
        }
    }

    @Synchronized
    private fun scanAndUploadNewInboxMms() {
        if (!hasReadSms()) return
        val prefs = Prefs(context)
        if (!prefs.isConfigured()) return
        if (prefs.lastSeenMmsId < 0L) {
            seedInitialMaxIdIfNeeded()
        }

        val db = OfflineQueueDb.get(context)
        val minId = prefs.lastSeenMmsId

        try {
            // msg_box = 1 (MESSAGE_BOX_INBOX), m_type = 132 (MESSAGE_TYPE_RETRIEVE_CONF = fully downloaded MMS)
            context.contentResolver.query(
                Uri.parse("content://mms"),
                arrayOf("_id", "sub", "sub_cs"),
                "msg_box = 1 AND m_type = 132 AND _id > ?",
                arrayOf(minId.toString()),
                "_id ASC"
            )?.use { cursor ->
                while (cursor.moveToNext()) {
                    val mmsId = cursor.getLong(0)
                    if (db.isMmsProcessed(mmsId)) {
                        if (mmsId > prefs.lastSeenMmsId) prefs.lastSeenMmsId = mmsId
                        continue
                    }

                    val rawSub = cursor.getString(1) ?: ""
                    val subject = decodeMmsSubject(rawSub)
                    val sender = readMmsSender(mmsId)
                    val (bodyText, mediaParts) = readMmsParts(mmsId)

                    val uploaded = uploadIncomingMms(
                        prefs = prefs,
                        mmsId = mmsId,
                        from = sender,
                        subject = subject,
                        body = bodyText,
                        parts = mediaParts
                    )
                    if (uploaded) {
                        db.markMmsProcessed(mmsId)
                        if (mmsId > prefs.lastSeenMmsId) {
                            prefs.lastSeenMmsId = mmsId
                        }
                        GatewayState.log("MMS <- $sender (${mediaParts.size} media part(s))")
                    }
                }
            }
        } catch (e: Exception) {
            GatewayState.log("MMS scan error: ${e.message}")
        }
    }

    private fun decodeMmsSubject(raw: String): String {
        if (raw.isBlank()) return ""
        return try {
            // Android Telephony.Mms stores UTF-8 bytes as ISO-8859-1 chars in the `sub` column
            String(raw.toByteArray(Charsets.ISO_8859_1), Charsets.UTF_8)
        } catch (_: Exception) {
            raw
        }
    }

    private fun readMmsSender(mmsId: Long): String {
        // type = 137 is PduHeaders.FROM in Android's content://mms/{id}/addr table
        try {
            context.contentResolver.query(
                Uri.parse("content://mms/$mmsId/addr"),
                arrayOf("address", "type"),
                "type = 137",
                null,
                null
            )?.use { c ->
                while (c.moveToNext()) {
                    val addr = c.getString(0)?.trim() ?: ""
                    if (addr.isNotBlank() && !addr.equals("insert-address-token", ignoreCase = true)) {
                        return addr
                    }
                }
            }
        } catch (_: Exception) {
        }
        return "Unknown"
    }

    private fun readMmsParts(mmsId: Long): Pair<String, List<ExtractedPart>> {
        val texts = mutableListOf<String>()
        val files = mutableListOf<ExtractedPart>()

        try {
            context.contentResolver.query(
                Uri.parse("content://mms/part"),
                arrayOf("_id", "ct", "name", "cl", "_data", "text"),
                "mid = ?",
                arrayOf(mmsId.toString()),
                "_id ASC"
            )?.use { c ->
                while (c.moveToNext()) {
                    val partId = c.getLong(0)
                    val ct = (c.getString(1) ?: "").trim().lowercase()
                    if (ct == "application/smil") continue

                    val name = (c.getString(3) ?: c.getString(2) ?: "part_$partId").trim()
                    val dataCol = c.getString(4)
                    val inlineText = c.getString(5)

                    if (ct == "text/plain") {
                        if (dataCol != null) {
                            val bytes = readPartBytes(partId)
                            if (bytes.isNotEmpty()) {
                                texts.add(String(bytes, Charsets.UTF_8))
                            }
                        } else if (!inlineText.isNullOrEmpty()) {
                            texts.add(inlineText)
                        }
                    } else if (ct.isNotEmpty()) {
                        val bytes = readPartBytes(partId)
                        if (bytes.isNotEmpty()) {
                            files.add(
                                ExtractedPart(
                                    filename = name.ifBlank { "mms_$partId.bin" },
                                    contentType = ct,
                                    bytes = bytes
                                )
                            )
                        }
                    }
                }
            }
        } catch (_: Exception) {
        }

        return texts.joinToString("\n") to files
    }

    private fun readPartBytes(partId: Long): ByteArray {
        return try {
            context.contentResolver.openInputStream(Uri.parse("content://mms/part/$partId"))?.use {
                it.readBytes()
            } ?: ByteArray(0)
        } catch (_: Exception) {
            ByteArray(0)
        }
    }

    private fun uploadIncomingMms(
        prefs: Prefs,
        mmsId: Long,
        from: String,
        subject: String,
        body: String,
        parts: List<ExtractedPart>
    ): Boolean {
        return try {
            val ownNum = SimHelper.collectTelemetry(context, prefs).phoneNumber
            val mp = MultipartBody.Builder()
                .setType(MultipartBody.FORM)
                .addFormDataPart("uid", "mms-$mmsId")
                .addFormDataPart("from", from)
                .addFormDataPart("to", ownNum)
                .addFormDataPart("subject", subject)
                .addFormDataPart("body", body)

            for (p in parts) {
                mp.addFormDataPart(
                    "files",
                    p.filename,
                    p.bytes.toRequestBody(p.contentType.toMediaTypeOrNull())
                )
            }

            val req = Request.Builder()
                .url("${prefs.dashboardUrl}/api/phone/mms/incoming")
                .header("Authorization", "Bearer ${prefs.phoneToken}")
                .post(mp.build())
                .build()

            httpClient.newCall(req).execute().use { resp ->
                resp.isSuccessful
            }
        } catch (_: Exception) {
            false
        }
    }
}
