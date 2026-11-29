import {
  createColumnHelper,
  createSortedRowModel,
  rowSortingFeature,
  sortFn_alphanumeric,
  sortFn_text,
  tableFeatures,
  type ColumnDef,
  type RowData,
} from "@tanstack/react-table"

export const tableFeaturesWithSort = tableFeatures({
  rowSortingFeature,
  sortedRowModel: createSortedRowModel(),
  sortFns: { alphanumeric: sortFn_alphanumeric, text: sortFn_text },
})

type F = typeof tableFeaturesWithSort

export type Columns<T extends RowData> = ColumnDef<F, T, any>[]

export function columnHelper<T extends RowData>() {
  return createColumnHelper<F, T>()
}
