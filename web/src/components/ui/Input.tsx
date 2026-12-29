import { cn } from '@/lib/utils';
import { useId, type InputHTMLAttributes, type TextareaHTMLAttributes } from 'react';

interface InputProps extends InputHTMLAttributes<HTMLInputElement> {
  label?: string;
}

export function Input({ label, className, id, ...props }: InputProps) {
  const autoId = useId();
  const inputId = id || autoId;
  return (
    <div className="space-y-1.5">
      {label && (
        <label htmlFor={inputId} className="block text-sm font-medium text-gray-700 dark:text-gray-300">{label}</label>
      )}
      <input
        id={inputId}
        className={cn(
          'w-full px-3 py-2 text-sm rounded-lg transition-all duration-200',
          'border border-gray-300/90 dark:border-white/[0.1]',
          'bg-white/90 backdrop-blur-sm dark:bg-[rgba(0,0,0,0.45)] dark:backdrop-blur-md',
          'text-gray-900 dark:text-white',
          'focus:outline-none focus:ring-2 focus:ring-accent/45 focus:border-accent',
          'placeholder:text-gray-400 dark:placeholder:text-gray-500',
          className
        )}
        {...props}
      />
    </div>
  );
}

interface TextareaProps extends TextareaHTMLAttributes<HTMLTextAreaElement> {
  label?: string;
}

export function Textarea({ label, className, id, ...props }: TextareaProps) {
  const autoId = useId();
  const textareaId = id || autoId;
  return (
    <div className="space-y-1.5">
      {label && (
        <label htmlFor={textareaId} className="block text-sm font-medium text-gray-700 dark:text-gray-300">{label}</label>
      )}
      <textarea
        id={textareaId}
        className={cn(
          'w-full px-3 py-2 text-sm rounded-lg transition-all duration-200 resize-none',
          'border border-gray-300/90 dark:border-white/[0.1]',
          'bg-white/90 backdrop-blur-sm dark:bg-[rgba(0,0,0,0.45)] dark:backdrop-blur-md',
          'text-gray-900 dark:text-white',
          'focus:outline-none focus:ring-2 focus:ring-accent/45 focus:border-accent',
          'placeholder:text-gray-400 dark:placeholder:text-gray-500',
          className
        )}
        {...props}
      />
    </div>
  );
}
