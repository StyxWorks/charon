import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { isAxiosError } from 'axios';
import { Bell, BellRing, Plus, Trash2, Edit2, Send } from 'lucide-react';
import { useEffect, useState, type FC, type FormEvent } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';

import { PROVIDER_TYPES_PATH } from '../api/notificationProviderMeta';
import { getProviders, createProvider, updateProvider, deleteProvider, testProvider, type NotificationProvider, getExternalTemplates, previewExternalTemplate, type ExternalTemplate, createExternalTemplate, updateExternalTemplate, deleteExternalTemplate, provisionWebPush, getWebPushVapidPublicKey, subscribeWebPush, listWebPushSubscriptions, unsubscribeWebPush, type WebPushSubscription } from '../api/notifications';
import { isBlankSetting } from '../components/notifications/generatedSettings';
import { setupPromptAfterSave, type SetupPrompt } from '../components/notifications/matrixEncryptionSettings';
import { PrivateNetworkCard } from '../components/notifications/PrivateNetworkCard';
import { ProviderForm } from '../components/notifications/ProviderForm';
import { Button, buttonVariants } from '../components/ui/Button';
import { Card } from '../components/ui/Card';
import { useAuth } from '../hooks/useAuth';
import { MATRIX_ENCRYPTION_QUERY_KEY } from '../hooks/useMatrixEncryption';
import { findProviderType, useNotificationProviderTypes } from '../hooks/useNotificationProviderTypes';
import { toast } from '../utils/toast';
import { urlBase64ToUint8Array } from '../utils/webpush';

import type { NotificationProviderType } from '../api/notificationProviderTypes';

/** The line under a provider's name: where it sends to, or why it does not. */
const providerDetail = (
  t: (key: string) => string,
  provider: NotificationProvider,
  typeInfo: NotificationProviderType | undefined,
): string => {
  if (typeInfo && !typeInfo.enabled) return t('notificationProviders.typeSwitchedOff');
  const destinations = typeInfo?.settings.filter((setting) => setting.destination) ?? [];
  const shown = destinations.find((setting) => !isBlankSetting(provider.settings?.[setting.key]));
  if (shown) return String(provider.settings?.[shown.key]);
  if (destinations.some((setting) => provider.stored_secrets?.includes(setting.key))) {
    return t('notificationProviders.addressSaved');
  }
  return provider.url || (provider.has_url ? t('permissions.hiddenForRole') : '');
};

const TemplateForm: FC<{
  initialData?: Partial<ExternalTemplate>;
  onClose: () => void;
  onSubmit: (data: Partial<ExternalTemplate>) => void;
  }> = ({ initialData, onClose, onSubmit }) => {
    const { t } = useTranslation();
    const { register, handleSubmit, getValues } = useForm({
    defaultValues: initialData || { template: 'custom', config: '' }
  });

  const [preview, setPreview] = useState<string | null>(null);
  const [previewErr, setPreviewErr] = useState<string | null>(null);

  const handlePreview = async () => {
    setPreview(null);
    setPreviewErr(null);
    const form = getValues();
    try {
      const res = await previewExternalTemplate(undefined, form.config, { Title: 'Preview Title', Message: 'Preview Message', Time: new Date().toISOString(), EventType: 'preview' });
      setPreview(res.parsed ? JSON.stringify(res.parsed, null, 2) : res.rendered);
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : String(err);
      setPreviewErr(msg || 'Preview failed');
    }
  };

  return (
    <form onSubmit={handleSubmit(onSubmit)} className="space-y-3">
      <div>
        <label htmlFor="template-name" className="block text-sm font-medium text-gray-700 dark:text-gray-300">{t('common.name')}</label>
        <input id="template-name" data-testid="template-name" {...register('name', { required: true })} className="mt-1 block w-full rounded-md" />
      </div>
      <div>
        <label htmlFor="template-description" className="block text-sm font-medium text-gray-700 dark:text-gray-300">{t('common.description')}</label>
        <input id="template-description" data-testid="template-description" {...register('description')} className="mt-1 block w-full rounded-md" />
      </div>
      <div>
        <label htmlFor="template-type" className="block text-sm font-medium text-gray-700 dark:text-gray-300">{t('notificationProviders.templateType')}</label>
        <select id="template-type" data-testid="template-type" {...register('template')} className="mt-1 block w-full rounded-md">
          <option value="minimal">{t('notificationProviders.minimal')}</option>
          <option value="detailed">{t('notificationProviders.detailed')}</option>
          <option value="custom">{t('notificationProviders.custom')}</option>
        </select>
      </div>
      <div>
        <label htmlFor="template-config" className="block text-sm font-medium text-gray-700 dark:text-gray-300">{t('notificationProviders.configJson')}</label>
        <textarea id="template-config" data-testid="template-config" {...register('config')} rows={6} className="mt-1 block w-full font-mono text-xs rounded-md" />
      </div>
      <div className="flex justify-end gap-2">
        <Button variant="secondary" onClick={onClose} data-testid="template-cancel-btn">{t('common.cancel')}</Button>
        <Button type="button" variant="secondary" onClick={handlePreview} data-testid="template-preview-btn">{t('notificationProviders.preview')}</Button>
        <Button type="submit" data-testid="template-save-btn">{t('common.save')}</Button>
      </div>
      {previewErr && <div className="text-sm text-red-600">{previewErr}</div>}
      {preview && (
        <div>
          <label className="block text-sm font-medium text-gray-700 dark:text-gray-300">{t('notificationProviders.preview')}</label>
          <pre className="mt-1 p-2 bg-gray-50 dark:bg-gray-800 rounded text-xs overflow-auto whitespace-pre-wrap">{preview}</pre>
        </div>
      )}
    </form>
  );
};

// supportsWebPushBrowserApi returns true if this browser can register a
// service worker and subscribe to push notifications at all.
const supportsWebPushBrowserApi = (): boolean =>
  typeof navigator !== 'undefined' && 'serviceWorker' in navigator && typeof window !== 'undefined' && 'PushManager' in window;

const WEBPUSH_SW_PATH = '/sw.js';

const WebPushCard: FC<{ isAdmin: boolean }> = ({ isAdmin }) => {
  const queryClient = useQueryClient();
  const [provisionName, setProvisionName] = useState('Web Push');
  const [vapidSubject, setVapidSubject] = useState('');
  const [subscribeError, setSubscribeError] = useState<string | null>(null);

  const browserSupported = supportsWebPushBrowserApi();

  const vapidQuery = useQuery({
    queryKey: ['webpushVapidPublicKey'],
    queryFn: getWebPushVapidPublicKey,
    enabled: browserSupported,
    retry: false,
  });

  const isProvisioned = Boolean(vapidQuery.data?.vapid_public_key);
  const notProvisioned = vapidQuery.isError && isAxiosError(vapidQuery.error) && vapidQuery.error.response?.status === 404;

  const subscriptionsQuery = useQuery({
    queryKey: ['webpushSubscriptions'],
    queryFn: listWebPushSubscriptions,
    enabled: browserSupported && isProvisioned,
  });

  const provisionMutation = useMutation({
    mutationFn: provisionWebPush,
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['webpushVapidPublicKey'] });
      queryClient.invalidateQueries({ queryKey: ['notificationProviders'] });
      toast.success('Web Push provisioned.');
      setVapidSubject('');
    },
    onError: (err: Error) => toast.error(err.message || 'Failed to provision Web Push.'),
  });

  const subscribeMutation = useMutation({
    mutationFn: subscribeWebPush,
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['webpushSubscriptions'] });
      toast.success('This device is now subscribed to push notifications.');
    },
  });

  const unsubscribeMutation = useMutation({
    mutationFn: unsubscribeWebPush,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['webpushSubscriptions'] }),
    onError: (err: Error) => toast.error(err.message || 'Failed to remove subscription.'),
  });

  const handleProvision = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    provisionMutation.mutate({ name: provisionName.trim() || 'Web Push', vapid_subject: vapidSubject.trim() });
  };

  const handleSubscribe = async () => {
    setSubscribeError(null);
    if (!vapidQuery.data?.vapid_public_key) return;

    try {
      const permission = await Notification.requestPermission();
      if (permission !== 'granted') {
        // Permission denial isn't a Charon-side error: show an inline
        // message only, make no backend call, create no provider-side row.
        setSubscribeError('Notification permission was not granted for this browser.');
        return;
      }

      const registration = await navigator.serviceWorker.register(WEBPUSH_SW_PATH);
      const subscription = await registration.pushManager.subscribe({
        userVisibleOnly: true,
        // Cast needed because TS's DOM lib types PushSubscriptionOptionsInit's
        // applicationServerKey as BufferSource<ArrayBuffer>, which a generic
        // Uint8Array<ArrayBufferLike> doesn't structurally satisfy — the
        // runtime value is a plain Uint8Array, which the Push API accepts.
        applicationServerKey: urlBase64ToUint8Array(vapidQuery.data.vapid_public_key) as BufferSource,
      });
      const json = subscription.toJSON();

      await subscribeMutation.mutateAsync({
        endpoint: json.endpoint ?? '',
        keys: { p256dh: json.keys?.p256dh ?? '', auth: json.keys?.auth ?? '' },
        user_agent: navigator.userAgent,
      });
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Failed to subscribe this device.';
      setSubscribeError(msg);
      toast.error(msg);
    }
  };

  const handleUnsubscribe = async (subscription: WebPushSubscription) => {
    try {
      if (browserSupported) {
        const registration = await navigator.serviceWorker.getRegistration(WEBPUSH_SW_PATH);
        const activeSubscription = await registration?.pushManager.getSubscription();
        // Only the device whose active subscription matches this row's
        // endpoint can be unsubscribed browser-side; rows for other devices
        // are removed backend-only below.
        if (activeSubscription && activeSubscription.endpoint === subscription.endpoint) {
          await activeSubscription.unsubscribe();
        }
      }
    } catch {
      // Browser-side cleanup is best-effort; the backend row is still removed.
    } finally {
      unsubscribeMutation.mutate(subscription.id);
    }
  };

  return (
    <Card className="p-6" data-testid="webpush-card">
      <h2 className="text-xl font-semibold text-gray-900 dark:text-white flex items-center gap-2 mb-3">
        <BellRing className="w-5 h-5" />
        Web Push
      </h2>

      {!browserSupported && (
        <p className="text-sm text-amber-600 dark:text-amber-400" data-testid="webpush-unsupported">
          This browser does not support Web Push notifications.
        </p>
      )}

      {browserSupported && vapidQuery.isLoading && (
        <p className="text-sm text-gray-500" data-testid="webpush-loading">Loading…</p>
      )}

      {browserSupported && notProvisioned && (
        isAdmin ? (
          <form onSubmit={handleProvision} className="space-y-3" data-testid="webpush-provision-form">
            <p className="text-sm text-gray-500">Web Push has not been set up yet. Provision it once to enable browser push notifications.</p>
            <div>
              <label htmlFor="webpush-provision-name" className="block text-sm font-medium text-gray-700 dark:text-gray-300">Name</label>
              <input
                id="webpush-provision-name"
                data-testid="webpush-provision-name"
                value={provisionName}
                onChange={(event) => setProvisionName(event.target.value)}
                className="mt-1 block w-full rounded-md border-gray-300 shadow-sm focus:border-blue-500 focus:ring-blue-500 dark:bg-gray-700 dark:border-gray-600 dark:text-white sm:text-sm"
              />
            </div>
            <div>
              <label htmlFor="webpush-vapid-subject" className="block text-sm font-medium text-gray-700 dark:text-gray-300">Contact URI (mailto: or https:)</label>
              <input
                id="webpush-vapid-subject"
                data-testid="webpush-vapid-subject"
                required
                value={vapidSubject}
                onChange={(event) => setVapidSubject(event.target.value)}
                placeholder="mailto:admin@example.com"
                className="mt-1 block w-full rounded-md border-gray-300 shadow-sm focus:border-blue-500 focus:ring-blue-500 dark:bg-gray-700 dark:border-gray-600 dark:text-white sm:text-sm"
              />
            </div>
            <Button type="submit" data-testid="webpush-provision-btn" isLoading={provisionMutation.isPending}>
              Provision Web Push
            </Button>
          </form>
        ) : (
          <p className="text-sm text-gray-500" data-testid="webpush-not-provisioned-message">
            Web Push has not been set up yet. Ask an administrator to provision it.
          </p>
        )
      )}

      {browserSupported && isProvisioned && (
        <div className="space-y-4">
          <div>
            <Button onClick={handleSubscribe} data-testid="webpush-subscribe-btn" isLoading={subscribeMutation.isPending}>
              Enable push notifications on this device
            </Button>
            {subscribeError && (
              <p className="text-sm text-red-600 mt-2" data-testid="webpush-subscribe-error">{subscribeError}</p>
            )}
          </div>

          <div>
            <h3 className="text-sm font-medium text-gray-900 dark:text-white mb-2">Subscribed devices</h3>
            <div className="grid gap-2" data-testid="webpush-subscriptions-list">
              {subscriptionsQuery.data?.map((subscription) => (
                <div
                  key={subscription.id}
                  className="flex items-center justify-between p-2 rounded border border-gray-200 dark:border-gray-700"
                  data-testid={`webpush-subscription-row-${subscription.id}`}
                >
                  <span className="text-sm text-gray-700 dark:text-gray-300 truncate max-w-xs">
                    {subscription.user_agent || subscription.endpoint}
                  </span>
                  <Button
                    size="sm"
                    variant="danger"
                    onClick={() => handleUnsubscribe(subscription)}
                    aria-label="Remove this device"
                    data-testid={`webpush-unsubscribe-${subscription.id}`}
                  >
                    <Trash2 className="w-4 h-4" />
                  </Button>
                </div>
              ))}
              {subscriptionsQuery.data?.length === 0 && (
                <p className="text-sm text-gray-500" data-testid="webpush-no-subscriptions">No devices subscribed yet.</p>
              )}
            </div>
          </div>
        </div>
      )}
    </Card>
  );
};

const Notifications: FC = () => {
  const { t } = useTranslation();
  const { user } = useAuth();
  const isAdmin = user?.role === 'admin';
  const queryClient = useQueryClient();
  const [isAdding, setIsAdding] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  // The provider whose form stays open after a save, so it can be set up. `saves` restarts the form from the saved values.
  const [awaitingSetup, setAwaitingSetup] = useState<{ id: string; prompt: SetupPrompt; saves: number } | null>(null);
  const [managingTemplates, setManagingTemplates] = useState(false);
  // The create form has its own flag, so saving a new template closes only the form and keeps the list in view.
  const [creatingTemplate, setCreatingTemplate] = useState(false);
  const [editingTemplateId, setEditingTemplateId] = useState<string | null>(null);
  const [updateIndicatorId, setUpdateIndicatorId] = useState<string | null>(null);

  const { data: providers, isLoading } = useQuery({
    queryKey: ['notificationProviders'],
    queryFn: getProviders,
  });

  const { data: externalTemplates, isLoading: externalTemplatesLoading } = useQuery({ queryKey: ['externalTemplates'], queryFn: getExternalTemplates });

  const { data: providerTypes } = useNotificationProviderTypes();
  // A type is unknown only once the list has loaded without it. Until then, rows say nothing about it.
  const isUnknownType = (type: string) => providerTypes !== undefined && !findProviderType(providerTypes, type);

  // The provider form shows a failed create or update itself, on the setting the server names or as a toast.
  const createMutation = useMutation({
    mutationFn: createProvider,
    onSuccess: (created) => {
      if (created?.encryption?.enabled) {
        // Listed at once, so its row can open before the list is read again.
        queryClient.setQueryData<NotificationProvider[]>(['notificationProviders'], (list) =>
          list && !list.some((provider) => provider.id === created.id) ? [...list, created] : list);
        setEditingId(created.id);
        setAwaitingSetup({ id: created.id, prompt: 'enabled', saves: 0 });
      }
      queryClient.invalidateQueries({ queryKey: ['notificationProviders'] });
      setIsAdding(false);
    },
  });

  const updateMutation = useMutation({
    mutationFn: ({ id, data }: { id: string; data: Partial<NotificationProvider>; previous: NotificationProvider }) =>
      updateProvider(id, data),
    onSuccess: (saved, variables) => {
      // A save can void the setup, so the cached status is dropped rather than shown.
      queryClient.removeQueries({ queryKey: [MATRIX_ENCRYPTION_QUERY_KEY, variables.id] });
      const prompt = setupPromptAfterSave(variables.data, variables.previous);
      if (prompt) {
        queryClient.setQueryData<NotificationProvider[]>(['notificationProviders'], (list) =>
          list?.map((provider) => (provider.id === variables.id ? saved : provider)));
        setAwaitingSetup((current) => ({ id: variables.id, prompt, saves: (current?.saves ?? 0) + 1 }));
      } else {
        setEditingId(null);
        setAwaitingSetup(null);
      }
      queryClient.invalidateQueries({ queryKey: ['notificationProviders'] });
      // Keep a deterministic update indicator for UI feedback and E2E stability.
      setUpdateIndicatorId(variables.id);
      toast.success(t('common.saved'));
    },
  });

  useEffect(() => {
    if (!updateIndicatorId) return;
    const timer = window.setTimeout(() => setUpdateIndicatorId(null), 3000);
    return () => window.clearTimeout(timer);
  }, [updateIndicatorId]);

  const deleteMutation = useMutation({
    mutationFn: deleteProvider,
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['notificationProviders'] });
    },
  });

  // Template failures show the server's message (for example a refused template or an unknown ID) as a toast (N8).
  const createTemplateMutation = useMutation({
    mutationFn: (data: Partial<ExternalTemplate>) => createExternalTemplate(data),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['externalTemplates'] });
      setCreatingTemplate(false);
    },
    onError: (err: Error) => toast.error(err.message),
  });

  const updateTemplateMutation = useMutation({
    mutationFn: ({ id, data }: { id: string; data: Partial<ExternalTemplate> }) => updateExternalTemplate(id, data),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['externalTemplates'] });
      setEditingTemplateId(null);
    },
    onError: (err: Error) => toast.error(err.message),
  });

  const deleteTemplateMutation = useMutation({
    mutationFn: (id: string) => deleteExternalTemplate(id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['externalTemplates'] }),
    onError: (err: Error) => toast.error(err.message),
  });

  const testMutation = useMutation({
    mutationFn: testProvider,
    onSuccess: () => alert(t('notificationProviders.testSent')),
    onError: (err: Error) => alert(`${t('notificationProviders.testFailed')}: ${err.message}`),
  });

  if (isLoading) return <div>{t('common.loading')}</div>;

  return (
    <div className="space-y-6">
      <div className="flex justify-between items-center">
        <h1 className="text-2xl font-bold text-gray-900 dark:text-white flex items-center gap-2">
          <Bell className="w-6 h-6" />
          {t('notificationProviders.title')}
        </h1>
        {isAdmin && (
          <div className="flex items-center gap-2">
            <Link to={PROVIDER_TYPES_PATH} className={buttonVariants({ variant: 'secondary' })} data-testid="manage-provider-types-link">
              {t('notificationProviders.manageProviderTypes')}
            </Link>
            <Button onClick={() => setIsAdding(true)} data-testid="add-provider-btn">
              <Plus className="w-4 h-4 mr-2" />
              {t('notificationProviders.addProvider')}
            </Button>
          </div>
        )}
      </div>

      <WebPushCard isAdmin={isAdmin} />

      {/* External Templates Management */}
      <div className="flex justify-between items-center">
        <h2 className="text-xl font-semibold text-gray-900 dark:text-white">{t('notificationProviders.externalTemplates')}</h2>
        <div className="flex items-center gap-2">
          {isAdmin && (
            <Button onClick={() => { setManagingTemplates(!managingTemplates); setCreatingTemplate(!managingTemplates); }} variant="secondary" size="sm">
              {managingTemplates ? t('notificationProviders.hideTemplates') : t('notificationProviders.manageTemplates')}
            </Button>
          )}
          {isAdmin && (
            <Button onClick={() => { setEditingTemplateId(null); setManagingTemplates(true); setCreatingTemplate(true); }}>
              <Plus className="w-4 h-4 mr-2" />{t('notificationProviders.newTemplate')}
            </Button>
          )}
        </div>
      </div>

      {/* Standard users always see the template list; create, edit and delete are administrator-only. */}
      {(managingTemplates || !isAdmin) && (
        <div className="space-y-4">
          {/* Template Form area */}
          {editingTemplateId !== null && (
            <Card className="p-4">
              {/* Keyed by template ID so switching templates remounts the form and loads the new defaults. */}
              <TemplateForm
                key={editingTemplateId}
                initialData={externalTemplates?.find((t: ExternalTemplate) => t.id === editingTemplateId) as Partial<ExternalTemplate>}
                onClose={() => setEditingTemplateId(null)}
                onSubmit={(data) => {
                  if (editingTemplateId) updateTemplateMutation.mutate({ id: editingTemplateId, data });
                  else createTemplateMutation.mutate(data as Partial<ExternalTemplate>);
                }}
              />
            </Card>
          )}

          {/* Create new when editingTemplateId is null and Manage Templates open -> show form */}
          {isAdmin && editingTemplateId === null && creatingTemplate && (
            <Card className="p-4">
              <h3 className="font-medium mb-2">{t('notificationProviders.createTemplate')}</h3>
              <TemplateForm
                key="new-template"
                onClose={() => setManagingTemplates(false)}
                onSubmit={(data) => createTemplateMutation.mutate(data as Partial<ExternalTemplate>)}
              />
            </Card>
          )}

          {/* List of templates */}
          <div className="grid gap-3" data-testid="external-templates-list">
            {externalTemplatesLoading && (
              <div className="text-sm text-gray-500" data-testid="external-templates-loading">
                {t('common.loading')}
              </div>
            )}
            {externalTemplates?.map((t_template: ExternalTemplate) => (
              <Card
                key={t_template.id}
                className="p-4 flex justify-between items-start"
                data-testid={`external-template-row-${t_template.id}`}
              >
                <div>
                  <h4 className="font-medium text-gray-900 dark:text-white">{t_template.name}</h4>
                  <p className="text-sm text-gray-500 mt-1">{t_template.description}</p>
                  {t_template.config && (
                    <pre className="mt-2 text-xs font-mono bg-gray-50 dark:bg-gray-800 p-2 rounded max-h-44 overflow-auto">{t_template.config}</pre>
                  )}
                </div>
                {isAdmin && (
                  <div className="flex flex-col gap-2 ml-4">
                    <Button size="sm" variant="secondary" onClick={() => { setCreatingTemplate(false); setEditingTemplateId(t_template.id); }} data-testid={`external-template-edit-${t_template.id}`}>
                      <Edit2 className="w-4 h-4" />
                    </Button>
                    {/* Stable test hook for async template list rendering. */}
                    <Button
                      size="sm"
                      variant="danger"
                      data-testid={`external-template-delete-${t_template.id}`}
                      onClick={() => { if (confirm(t('notificationProviders.deleteTemplateConfirm'))) deleteTemplateMutation.mutate(t_template.id); }}
                    >
                      <Trash2 className="w-4 h-4" />
                    </Button>
                  </div>
                )}
              </Card>
            ))}
            {externalTemplates?.length === 0 && (
              <div className="text-sm text-gray-500">{t('notificationProviders.noExternalTemplates')}</div>
            )}
          </div>
        </div>
      )}

      {isAdding && (
        <Card className="p-6 mb-6 border-blue-500 border-2">
          <h3 className="text-lg font-medium mb-4">{t('notificationProviders.addNewProvider')}</h3>
          <ProviderForm
            isAdmin={isAdmin}
            onClose={() => setIsAdding(false)}
            onSubmit={(data) => createMutation.mutateAsync(data)}
          />
        </Card>
      )}

      <div className="grid gap-4">
        {providers?.map((provider) => (
          <Card key={provider.id} className="p-4" data-testid={`provider-row-${provider.id}`}>
            {editingId === provider.id && !isUnknownType(provider.type) ? (
              <ProviderForm
                key={awaitingSetup?.id === provider.id ? awaitingSetup.saves : 0}
                initialData={provider}
                isAdmin={isAdmin}
                setupPrompt={awaitingSetup?.id === provider.id ? awaitingSetup.prompt : undefined}
                onClose={() => { setEditingId(null); setAwaitingSetup(null); }}
                onSubmit={(data) => updateMutation.mutateAsync({ id: provider.id, data, previous: provider })}
              />
            ) : (
              <div className="flex items-center justify-between">
                <div className="flex items-center gap-4">
                  <div className={`p-2 rounded-full ${provider.enabled ? 'bg-green-100 text-green-600' : 'bg-gray-100 text-gray-400'}`}>
                    <Bell className="w-5 h-5" />
                  </div>
                  <div>
                    <h3 className="font-medium text-gray-900 dark:text-white">{provider.name}</h3>
                    {updateIndicatorId === provider.id && (
                      <span className="text-xs text-green-600" data-testid={`provider-update-indicator-${provider.id}`}>
                        {t('common.saved')}
                      </span>
                    )}
                    {isUnknownType(provider.type) && (
                      <div className="mt-2 space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span
                            className="text-xs font-semibold bg-amber-100 text-amber-800 dark:bg-amber-900 dark:text-amber-200 px-2 py-0.5 rounded"
                            data-testid={`provider-deprecated-status-${provider.id}`}
                          >
                            {t('notificationProviders.deprecatedReadOnly')}
                          </span>
                          <span
                            className="text-xs font-semibold bg-gray-200 text-gray-700 dark:bg-gray-700 dark:text-gray-200 px-2 py-0.5 rounded"
                            data-testid={`provider-nondispatch-status-${provider.id}`}
                          >
                            {t('notificationProviders.nonDispatch')}
                          </span>
                        </div>
                        <p
                          className="text-xs text-gray-600 dark:text-gray-300"
                          data-testid={`provider-deprecated-message-${provider.id}`}
                        >
                          {t('notificationProviders.deprecatedProviderMessage')}
                        </p>
                      </div>
                    )}
                    <div className="text-sm text-gray-500 dark:text-gray-400 flex items-center gap-2">
                      {providerTypes && (
                        <span className="text-xs font-bold bg-gray-100 dark:bg-gray-700 px-2 py-0.5 rounded">
                          {findProviderType(providerTypes, provider.type)?.display_name ?? t('notificationProviders.unknownType')}
                        </span>
                      )}
                      <span className="truncate max-w-xs opacity-50">
                        {providerDetail(t, provider, findProviderType(providerTypes, provider.type))}
                      </span>
                    </div>
                  </div>
                </div>

                <div className="flex items-center gap-2">
                  {isAdmin && !isUnknownType(provider.type) && (
                    <Button
                      variant="secondary"
                      size="sm"
                      onClick={() => testMutation.mutate(provider)}
                      isLoading={testMutation.isPending}
                      title={t('notificationProviders.sendTest')}
                      aria-label={t('notificationProviders.sendTest')}
                    >
                      <Send className="w-4 h-4" />
                    </Button>
                  )}
                  {isAdmin && !isUnknownType(provider.type) && (
                    <Button variant="secondary" size="sm" onClick={() => { setEditingId(provider.id); setAwaitingSetup(null); }} aria-label={t('common.edit')}>
                      <Edit2 className="w-4 h-4" />
                    </Button>
                  )}
                  {isAdmin && (
                    <Button
                      variant="danger"
                      size="sm"
                      onClick={() => {
                        if (confirm(t('notificationProviders.deleteConfirm'))) deleteMutation.mutate(provider.id);
                      }}
                      aria-label={t('common.delete')}
                    >
                      <Trash2 className="w-4 h-4" />
                    </Button>
                  )}
                </div>
              </div>
            )}
          </Card>
        ))}

        {providers?.length === 0 && !isAdding && (
          <div className="text-center py-12 text-gray-500 bg-gray-50 dark:bg-gray-800 rounded-lg border-2 border-dashed border-gray-200 dark:border-gray-700">
            {t('notificationProviders.noProviders')}
          </div>
        )}
      </div>

      <PrivateNetworkCard isAdmin={isAdmin} />
    </div>
  );
};

export default Notifications;
