export function FieldLabel({
  children,
  required,
}: {
  children: string
  required?: boolean
}) {
  return (
    <span>
      {children}
      {required && (
        <span aria-hidden="true" className="ml-1 text-red-700">
          *
        </span>
      )}
    </span>
  )
}
