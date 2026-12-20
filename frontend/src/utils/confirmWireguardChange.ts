import { Modal } from 'ant-design-vue';
import { translate, type AppLocale } from '@/i18n/messages';

export function confirmWireguardChange(locale: AppLocale): Promise<boolean> {
  return new Promise((resolve) => {
    Modal.confirm({
      title: translate('wireguard.confirmTitle', locale),
      content: translate('wireguard.interruption', locale),
      okText: translate('action.confirm', locale),
      cancelText: translate('action.cancel', locale),
      onOk: () => resolve(true),
      onCancel: () => resolve(false),
    });
  });
}
