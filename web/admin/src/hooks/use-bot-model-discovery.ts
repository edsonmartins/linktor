'use client'

import { useEffect, useRef, useState } from 'react'
import { useTranslations } from 'next-intl'
import { useToast } from '@/hooks/use-toast'
import { api, ApiError } from '@/lib/api'
import type { AIProvider, AIProviderValidateResponse, CustomAPIStyle } from '@/types'

export interface BotModelDiscoveryInput {
  provider: AIProvider
  /** Raw typed token; trimmed here and the redaction marker treated as empty. Empty means stored/global credential. */
  token: string
  /** Edit only: bot being edited. Custom always sends it; others only without a typed token. */
  botId?: string
  /** Custom only: current base URL input (trimmed here; the backend normalizes it). */
  baseUrl?: string
  /** Custom only: current API style. */
  apiStyle?: CustomAPIStyle
  /** Custom edit: endpoint runs without authentication. A typed token wins. */
  tokenless?: boolean
}

export interface BotModelDiscoveryOptions {
  /** Latest-generation success: the listed models. */
  onSuccess?: (models: string[]) => void
  /** Latest-generation failure (after models are cleared; the toast is emitted here). */
  onError?: () => void
  /** Inputs changed: models/selection were invalidated. */
  onClear?: () => void
}

export interface BotModelDiscovery {
  models: string[]
  loading: boolean
  discoverModels: (input: BotModelDiscoveryInput) => Promise<void>
  clearDiscovery: () => void
  invalidateDiscovery: () => void
}

// Public message from the backend envelope; the client-synthesized
// "API Error: <status> ..." fallback is never shown to the user.
function backendErrorMessage(error: unknown): string {
  if (!(error instanceof ApiError)) return ''
  const data = error.data as { error?: { message?: string }; message?: string } | null | undefined
  const message = data?.error?.message ?? data?.message ?? ''
  return typeof message === 'string' ? message.trim() : ''
}

/**
 * Shared [View models] controller for the bot create dialog and the edit page:
 * builds POST /ai/providers/{provider}/validate, guards against stale
 * responses, owns loading state, blocks double clicks and shows the error
 * toast. Success/failure/clear callbacks let each screen update its own
 * selection and probe context.
 */
export function useBotModelDiscovery(options: BotModelDiscoveryOptions = {}): BotModelDiscovery {
  const t = useTranslations('bots')
  const { toast } = useToast()
  const optionsRef = useRef(options)
  optionsRef.current = options
  const [models, setModels] = useState<string[]>([])
  const [loading, setLoading] = useState(false)
  const requestRef = useRef(0)
  const inFlightRef = useRef(false)

  // Unmounting invalidates any in-flight request so a late answer cannot call
  // screen callbacks, update state or show the global error toast.
  useEffect(() => {
    return () => {
      requestRef.current += 1
      inFlightRef.current = false
    }
  }, [])

  // Invalidate pending responses and end loading without touching the listed
  // models or the screen selection (used when saving the edit page).
  const invalidateDiscovery = () => {
    requestRef.current += 1
    inFlightRef.current = false
    setLoading(false)
  }

  const clearDiscovery = () => {
    invalidateDiscovery()
    setModels([])
    optionsRef.current.onClear?.()
  }

  const discoverModels = async (input: BotModelDiscoveryInput) => {
    if (inFlightRef.current) return
    const requestId = ++requestRef.current
    inFlightRef.current = true
    setLoading(true)
    // Capture the callbacks at click time so a refetch while the request is in
    // flight cannot rebase the probe snapshots on newer persisted values.
    const { onSuccess, onError } = optionsRef.current
    const body: Record<string, string | boolean> = {}
    const trimmedToken = input.token.trim()
    // The backend PUT treats the reserved redaction marker as "keep the
    // stored token"; never send it as a literal credential (any provider).
    const typedToken = trimmedToken === '__redacted__' ? '' : trimmedToken
    if (typedToken) body.api_key = typedToken
    if (input.provider === 'custom') {
      body.base_url = (input.baseUrl ?? '').trim()
      body.api_style = input.apiStyle ?? 'chat_completions'
      if (input.botId) body.bot_id = input.botId
      if (input.tokenless && !typedToken) body.tokenless = true
    } else if (input.botId && !typedToken) {
      body.bot_id = input.botId
    }
    try {
      const data = await api.post<AIProviderValidateResponse>(
        `/ai/providers/${input.provider}/validate`,
        body,
      )
      if (requestId !== requestRef.current) return
      const list = data.models ?? []
      setModels(list)
      onSuccess?.(list)
    } catch (error) {
      if (requestId !== requestRef.current) return
      setModels([])
      onError?.()
      toast({
        title: t('modelsFetchFailed'),
        description: backendErrorMessage(error) || t('modelsFetchErrorHint'),
        variant: 'error',
      })
    } finally {
      if (requestId === requestRef.current) {
        inFlightRef.current = false
        setLoading(false)
      }
    }
  }

  return { models, loading, discoverModels, clearDiscovery, invalidateDiscovery }
}
