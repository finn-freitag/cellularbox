package com.finnfreitag.cellularbox.store

import android.content.ContentValues
import android.content.Context
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper

/**
 * Persistent local SQLite queue ensuring incoming SMS and outbound status updates
 * are never lost if Wi-Fi/LTE drops while the phone receives an SMS.
 */
class OfflineQueueDb(context: Context) :
    SQLiteOpenHelper(context.applicationContext, "cellularbox_queue.db", null, 1) {

    data class QueuedFrame(
        val uid: String,
        val kind: String,
        val payloadJson: String
    )

    override fun onCreate(db: SQLiteDatabase) {
        db.execSQL(
            """
            CREATE TABLE IF NOT EXISTS outbound_frames (
                uid TEXT PRIMARY KEY,
                kind TEXT NOT NULL,
                payload_json TEXT NOT NULL,
                created_at INTEGER NOT NULL
            )
            """.trimIndent()
        )
        db.execSQL(
            """
            CREATE TABLE IF NOT EXISTS processed_mms (
                mms_id INTEGER PRIMARY KEY,
                processed_at INTEGER NOT NULL
            )
            """.trimIndent()
        )
    }

    override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) = Unit

    @Synchronized
    fun enqueueFrame(uid: String, kind: String, payloadJson: String) {
        val cv = ContentValues().apply {
            put("uid", uid)
            put("kind", kind)
            put("payload_json", payloadJson)
            put("created_at", System.currentTimeMillis())
        }
        writableDatabase.insertWithOnConflict("outbound_frames", null, cv, SQLiteDatabase.CONFLICT_REPLACE)
    }

    @Synchronized
    fun removeFrame(uid: String) {
        writableDatabase.delete("outbound_frames", "uid = ?", arrayOf(uid))
    }

    @Synchronized
    fun listPendingFrames(limit: Int = 50): List<QueuedFrame> {
        val out = mutableListOf<QueuedFrame>()
        readableDatabase.query(
            "outbound_frames",
            arrayOf("uid", "kind", "payload_json"),
            null,
            null,
            null,
            null,
            "created_at ASC",
            limit.toString()
        ).use { c ->
            while (c.moveToNext()) {
                out.add(
                    QueuedFrame(
                        uid = c.getString(0),
                        kind = c.getString(1),
                        payloadJson = c.getString(2)
                    )
                )
            }
        }
        return out
    }

    @Synchronized
    fun isMmsProcessed(mmsId: Long): Boolean {
        readableDatabase.query(
            "processed_mms",
            arrayOf("mms_id"),
            "mms_id = ?",
            arrayOf(mmsId.toString()),
            null,
            null,
            null
        ).use { c ->
            return c.moveToFirst()
        }
    }

    @Synchronized
    fun markMmsProcessed(mmsId: Long) {
        val cv = ContentValues().apply {
            put("mms_id", mmsId)
            put("processed_at", System.currentTimeMillis())
        }
        writableDatabase.insertWithOnConflict("processed_mms", null, cv, SQLiteDatabase.CONFLICT_IGNORE)
    }

    companion object {
        @Volatile
        private var instance: OfflineQueueDb? = null

        fun get(context: Context): OfflineQueueDb {
            return instance ?: synchronized(this) {
                instance ?: OfflineQueueDb(context).also { instance = it }
            }
        }
    }
}
