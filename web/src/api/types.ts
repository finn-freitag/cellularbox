export interface User {
  id: string
  email: string
  name: string
  role: 'admin' | 'user'
  created_at: string
}

export interface InstanceSettings {
  allow_registration: boolean
}

export interface UIStatus {
  setup_required: boolean
  allow_registration: boolean
  version: string
  public_url: string
}

export interface Phone {
  id: string
  user_id: string
  name: string
  token_prefix: string
  phone_number: string
  reported_number: string
  number_override: string
  carrier: string
  device_model: string
  android_version: string
  app_version: string
  sim_slot: number
  battery_pct: number
  signal_dbm: number
  capabilities: string[]
  ussd_code: string
  ussd_regex: string
  ussd_interval_min: number
  balance_amount: string
  balance_currency: string
  balance_raw: string
  balance_updated_at: string
  last_ussd_error: string
  balance_alert_threshold: string
  balance_alert_to: string
  balance_alert_sent_at: string
  balance_low: boolean
  keepalive_enabled: boolean
  keepalive_interval_days: number
  keepalive_to: string
  keepalive_body: string
  keepalive_reset_on_activity: boolean
  mms_send_enabled: boolean
  keepalive_started_at: string
  keepalive_last_sent_at: string
  keepalive_next_at: string
  keepalive_pending_msg_id?: string
  last_keepalive_error: string
  last_outbound_sent_at: string
  last_seen_at: string
  created_at: string
  online: boolean
}

export type ScopeMode = 'none' | 'all' | 'allowlist'

export interface APIKey {
  id: string
  name: string
  key_prefix: string
  phone_ids: string[]
  send_mode: ScopeMode
  send_numbers: string[]
  receive_mode: ScopeMode
  receive_numbers: string[]
  allow_ussd: boolean
  last_used_at: string
  created_at: string
}

export interface Attachment {
  id: string
  message_id: string
  filename: string
  content_type: string
  size_bytes: number
  url: string
  created_at: string
}

export interface Message {
  id: string
  seq: number
  phone_id: string
  api_key_id?: string
  direction: 'outbound' | 'inbound'
  type: 'sms' | 'mms'
  from: string
  to: string
  subject?: string
  body: string
  status: 'queued' | 'dispatched' | 'sent' | 'delivered' | 'failed' | 'received'
  error?: string
  parts_count: number
  attachments?: Attachment[]
  created_at: string
  updated_at: string
}

export interface Webhook {
  id: string
  name: string
  url: string
  secret: string
  enabled: boolean
  events: string[]
  phone_ids: string[]
  from_mode: 'all' | 'allowlist'
  from_numbers: string[]
  include_inline_media: boolean
  created_at: string
}

export interface WebhookDelivery {
  id: string
  webhook_id: string
  message_id: string
  event: string
  status: 'pending' | 'delivered' | 'failed'
  attempts: number
  response_code: number
  response_body: string
  duration_ms: number
  created_at: string
}

export interface OverviewData {
  phones_total: number
  phones_online: number
  api_keys_total: number
  webhooks_total: number
  inbound_24h: number
  outbound_24h: number
  mms_24h: number
  phones: Phone[]
  recent_messages: Message[]
}

export interface PhoneLog {
  id: number
  phone_id: string
  source: 'phone' | 'server'
  ts: string
  text: string
}
