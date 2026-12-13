ALTER TABLE single_use_image_keys
    DROP CONSTRAINT IF EXISTS single_use_image_keys_image_spec_check;

ALTER TABLE single_use_image_keys
    ADD CONSTRAINT single_use_image_keys_image_spec_check CHECK (
        CASE
            WHEN image_size ~ '^[0-9]{3,4}x[0-9]{3,4}$' THEN
                split_part(image_size, 'x', 1)::integer BETWEEN 256 AND 4096
                AND split_part(image_size, 'x', 2)::integer BETWEEN 256 AND 4096
                AND split_part(image_size, 'x', 1)::bigint
                    * split_part(image_size, 'x', 2)::bigint
                    * image_count::bigint <= 50000000
            ELSE false
        END
        AND quality IN ('low','medium','high')
        AND image_count BETWEEN 1 AND 10
        AND output_format IN ('png','jpeg','webp')
    );
