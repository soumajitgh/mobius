import { tva } from '@gluestack-ui/utils/nativewind-utils';
import { isWeb } from '@gluestack-ui/utils/nativewind-utils';
const baseStyle = isWeb ? 'flex flex-col relative z-0' : '';

export const cardStyle = tva({
  base: `${baseStyle} flex-col bg-card border border-border rounded-xl`,
  variants: {
    size: {
      default: 'p-3 gap-3',
      sm: 'p-3 gap-2',
    },
  },
  defaultVariants: {
    size: 'default',
  },
});
